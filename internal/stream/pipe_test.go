package stream

import (
	"EverythingSuckz/fsb/config"
	"bytes"
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/celestix/gotgproto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"
)

type countingWriter struct {
	writes int64
	bytes  int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.writes++
	c.bytes += int64(len(p))
	return len(p), nil
}

func TestStreamPipeWriteToExactBytes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	b1 := bytes.Repeat([]byte("A"), 1024*1024)
	b2 := bytes.Repeat([]byte("B"), 1024*1024)
	q := make(chan []byte, 2)
	q <- b1
	q <- b2
	close(q)

	p := &StreamPipe{
		ctx:        ctx,
		cancel:     cancel,
		log:        zap.NewNop(),
		blockSize:  1024 * 1024,
		totalBytes: int64(len(b1) + len(b2)),
		blockQueue: q,
	}

	var dst countingWriter
	written, err := io.Copy(&dst, p)
	if err != nil {
		t.Fatalf("io.Copy failed: %v", err)
	}
	if written != p.totalBytes {
		t.Fatalf("written=%d want=%d", written, p.totalBytes)
	}
	if dst.writes != 2 {
		t.Fatalf("expected 2 direct writes (1 per block), got %d", dst.writes)
	}
}

func TestStreamPipeWriteToPipeDrained(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	q := make(chan []byte, 1)
	q <- []byte("partial")
	close(q)

	p := &StreamPipe{
		ctx:        ctx,
		cancel:     cancel,
		log:        zap.NewNop(),
		blockSize:  1024,
		totalBytes: 100,
		blockQueue: q,
	}

	var buf bytes.Buffer
	written, err := io.Copy(&buf, p)
	if !errors.Is(err, ErrPipeDrained) {
		t.Fatalf("expected ErrPipeDrained, got %v", err)
	}
	if written != 7 {
		t.Fatalf("expected 7 bytes written before drain, got %d", written)
	}
}

func TestStreamPipeFloodWaitRetrySucceeds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var attempts int32
	p := &StreamPipe{
		ctx:       ctx,
		cancel:    cancel,
		log:       zap.NewNop(),
		blockSize: 64 * 1024,
		fetchFunc: func(ctx context.Context, offset int64) ([]byte, error) {
			if atomic.AddInt32(&attempts, 1) == 1 {
				return nil, tgerr.New(420, "FLOOD_WAIT_1")
			}
			return []byte("ok-block"), nil
		},
	}

	start := time.Now()
	data, err := p.downloadBlockWithRetry(0)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("expected retry to recover from FLOOD_WAIT_1, got error: %v", err)
	}
	if string(data) != "ok-block" {
		t.Fatalf("unexpected data: %q", string(data))
	}
	if elapsed < 1*time.Second {
		t.Fatalf("expected wait >= 1s for FLOOD_WAIT_1, elapsed=%v", elapsed)
	}
	if atomic.LoadInt32(&attempts) != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
}

func TestStreamPipeFloodWaitCancelsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())

	p := &StreamPipe{
		ctx:       ctx,
		cancel:    cancel,
		log:       zap.NewNop(),
		blockSize: 64 * 1024,
		fetchFunc: func(ctx context.Context, offset int64) ([]byte, error) {
			return nil, tgerr.New(420, "FLOOD_WAIT_10")
		},
	}

	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()

	start := time.Now()
	_, err := p.downloadBlockWithRetry(0)
	elapsed := time.Since(start)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("expected fast cancellation during FLOOD_WAIT, took %v", elapsed)
	}
}

func TestStreamPipeFailoverOnDeadEngineConcurrent(t *testing.T) {
	origConc := config.ValueOf.StreamConcurrency
	origBuf := config.ValueOf.StreamBufferCount
	origRetries := config.ValueOf.StreamMaxRetries
	config.ValueOf.StreamConcurrency = 4
	config.ValueOf.StreamBufferCount = 4
	config.ValueOf.StreamMaxRetries = 3
	defer func() {
		config.ValueOf.StreamConcurrency = origConc
		config.ValueOf.StreamBufferCount = origBuf
		config.ValueOf.StreamMaxRetries = origRetries
	}()

	deadClient := &gotgproto.Client{}
	healthyClient := &gotgproto.Client{}
	locA := &tg.InputDocumentFileLocation{ID: 1, AccessHash: 111}
	locB := &tg.InputDocumentFileLocation{ID: 1, AccessHash: 222}

	const blockSize = 64 * 1024
	const totalBytes = blockSize * 4 // 4 blocks fetched concurrently in 1 batch

	var failoverCalls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	p := &StreamPipe{
		ctx:        ctx,
		cancel:     cancel,
		log:        zap.NewNop(),
		client:     deadClient,
		location:   locA,
		start:      0,
		end:        totalBytes - 1,
		blockSize:  blockSize,
		totalBytes: totalBytes,
		blockQueue: make(chan []byte, 4),
		failoverFunc: func(ctx context.Context, cause error) (*gotgproto.Client, tg.InputFileLocationClass, error) {
			failoverCalls.Add(1)
			return healthyClient, locB, nil
		},
	}
	p.fetchFunc = func(ctx context.Context, offset int64) ([]byte, error) {
		curClient, curLoc := p.getTarget()
		if curClient == deadClient {
			return nil, errors.New("rpcDoRequest: retryUntilAck: engine forcibly closed: context canceled")
		}
		docLoc, ok := curLoc.(*tg.InputDocumentFileLocation)
		if !ok || docLoc.AccessHash != 222 {
			return nil, errors.New("stale per-bot location after failover")
		}
		buf := bytes.Repeat([]byte{byte('A' + (offset / blockSize))}, blockSize)
		return buf, nil
	}

	go p.prefetch()

	var out bytes.Buffer
	written, err := io.Copy(&out, p)
	if err != nil {
		t.Fatalf("expected seamless stream failover, got error: %v", err)
	}
	if written != totalBytes {
		t.Fatalf("written=%d, want %d", written, totalBytes)
	}
	if calls := failoverCalls.Load(); calls != 1 {
		t.Fatalf("expected deduplicated single failover call across 4 concurrent blocks, got %d", calls)
	}
	data := out.Bytes()
	for idx, wantByte := range []byte{'A', 'B', 'C', 'D'} {
		start := idx * blockSize
		if data[start] != wantByte || data[start+blockSize-1] != wantByte {
			t.Fatalf("corrupted block %d after failover", idx)
		}
	}
}

// BenchmarkStreamPipeCopy4MB measures copying 4 x 1MB blocks through StreamPipe.
func BenchmarkStreamPipeCopy4MB(b *testing.B) {
	const blockSize = 1024 * 1024
	const numBlocks = 4
	const totalBytes = blockSize * numBlocks

	block := make([]byte, blockSize)
	for i := range block {
		block[i] = byte(i)
	}

	b.ReportAllocs()
	b.SetBytes(totalBytes)
	b.ResetTimer()

	var totalWrites int64
	for i := 0; i < b.N; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		q := make(chan []byte, numBlocks)
		for j := 0; j < numBlocks; j++ {
			q <- block
		}
		close(q)

		p := &StreamPipe{
			ctx:        ctx,
			cancel:     cancel,
			log:        zap.NewNop(),
			blockSize:  blockSize,
			totalBytes: totalBytes,
			blockQueue: q,
		}

		dst := &countingWriter{}
		written, err := io.Copy(dst, p)
		cancel()
		if err != nil {
			b.Fatalf("copy failed: %v", err)
		}
		if written != totalBytes {
			b.Fatalf("written=%d want=%d", written, totalBytes)
		}
		totalWrites += dst.writes
	}
	b.ReportMetric(float64(totalWrites)/float64(b.N), "write_calls/4MB")
}
