package stream

import (
	"EverythingSuckz/fsb/config"
	"EverythingSuckz/fsb/internal/utils"
	"context"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/celestix/gotgproto"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"go.uber.org/zap"
)

// calculateBlockSize func determines optimal block size based on the range requested.
// Smaller ranges use smaller blocks to reduce wasted bandwidth during seeks.
func calculateBlockSize(start, end int64) int64 {
	size := end - start + 1

	switch {
	case size < 512*1024: // < 512KB
		return 64 * 1024 // 64KB blocks
	case size < 4*1024*1024: // < 4MB
		return 256 * 1024 // 256KB blocks
	case size < 32*1024*1024: // < 32MB
		return 512 * 1024 // 512KB blocks
	default:
		return 1024 * 1024 // 1MB blocks by default
	}
}

// FailoverFunc switches the stream pipe to a healthy MTProto client and
// matching per-bot InputFileLocation when the current worker's engine closes.
type FailoverFunc func(ctx context.Context, cause error) (*gotgproto.Client, tg.InputFileLocationClass, error)

// StreamPipe reads data from Telegram with concurrent prefetching. implements `io.ReadCloser`.
// credits: [teldrive](https://github.com/tgdrive/teldrive/blob/1071a6e8b5a4076cacc5a0989ef245fae517d837/internal/reader/tg_reader.go)
type StreamPipe struct {
	ctx    context.Context
	cancel context.CancelFunc
	log    *zap.Logger

	// tg connection
	targetMu     sync.RWMutex
	client       *gotgproto.Client
	location     tg.InputFileLocationClass
	failoverFunc FailoverFunc
	fetchFunc    func(ctx context.Context, offset int64) ([]byte, error)

	// range stuff
	start      int64
	end        int64
	blockSize  int64
	totalBytes int64

	// prefetch pipeline
	blockQueue chan []byte

	// current read state
	currentBlock []byte
	blockOffset  int64
	bytesRead    int64

	// lifecycle
	closeOnce sync.Once
}

// class function which creates a StreamPipe with default configuration.
func NewStreamPipe(
	ctx context.Context,
	client *gotgproto.Client,
	location tg.InputFileLocationClass,
	start, end int64,
	log *zap.Logger,
) (io.ReadCloser, error) {
	return NewStreamPipeWithFailover(ctx, client, location, start, end, log, nil)
}

// NewStreamPipeWithFailover creates a StreamPipe that can switch to another
// healthy bot worker mid-stream if the active MTProto engine closes.
func NewStreamPipeWithFailover(
	ctx context.Context,
	client *gotgproto.Client,
	location tg.InputFileLocationClass,
	start, end int64,
	log *zap.Logger,
	failoverFunc FailoverFunc,
) (io.ReadCloser, error) {

	if start > end {
		return nil, fmt.Errorf("invalid range: start (%d) > end (%d)", start, end)
	}

	ctx, cancel := context.WithCancel(ctx)

	totalBytes := end - start + 1
	blockSize := calculateBlockSize(start, end)

	p := &StreamPipe{
		ctx:          ctx,
		cancel:       cancel,
		log:          log.Named("StreamPipe"),
		client:       client,
		location:     location,
		failoverFunc: failoverFunc,
		start:        start,
		end:          end,
		blockSize:    blockSize,
		totalBytes:   totalBytes,
		blockQueue:   make(chan []byte, config.ValueOf.StreamBufferCount),
	}
	p.fetchFunc = p.downloadBlock

	// start prefetching in background
	go p.prefetch()

	return p, nil
}

func (p *StreamPipe) getTarget() (*gotgproto.Client, tg.InputFileLocationClass) {
	p.targetMu.RLock()
	defer p.targetMu.RUnlock()
	return p.client, p.location
}

func (p *StreamPipe) tryFailover(ctx context.Context, failedClient *gotgproto.Client, cause error) bool {
	if p.failoverFunc == nil || p.ctx.Err() != nil {
		return false
	}
	p.targetMu.Lock()
	defer p.targetMu.Unlock()

	// Another concurrent block goroutine already switched away from failedClient.
	if p.client != failedClient {
		return true
	}

	newClient, newLocation, err := p.failoverFunc(ctx, cause)
	if err != nil || newClient == nil || newLocation == nil {
		return false
	}
	p.client = newClient
	p.location = newLocation
	return true
}

// Read implements io.Reader
func (p *StreamPipe) Read(buf []byte) (n int, err error) {
	if p.bytesRead >= p.totalBytes {
		p.log.Debug("EOF (bytesread == contentLength)")
		p.currentBlock = nil
		return 0, io.EOF
	}

	// need a new block?
	if p.blockOffset >= int64(len(p.currentBlock)) {
		p.currentBlock = nil
		select {
		case block, ok := <-p.blockQueue:
			if !ok {
				if p.bytesRead >= p.totalBytes {
					return 0, io.EOF
				}
				return 0, ErrPipeDrained
			}
			p.currentBlock = block
			p.blockOffset = 0
		case <-p.ctx.Done():
			return 0, p.ctx.Err()
		}
	}

	// copy available data clamped to totalBytes
	chunk := p.currentBlock[p.blockOffset:]
	if remaining := p.totalBytes - p.bytesRead; int64(len(chunk)) > remaining {
		chunk = chunk[:remaining]
	}
	n = copy(buf, chunk)
	p.blockOffset += int64(n)
	p.bytesRead += int64(n)
	if p.blockOffset >= int64(len(p.currentBlock)) {
		p.currentBlock = nil
	}

	return n, nil
}

// WriteTo implements io.WriterTo, writing prefetched blocks directly to w
// without an intermediate 32KB copy buffer.
func (p *StreamPipe) WriteTo(w io.Writer) (int64, error) {
	var written int64
	for p.bytesRead < p.totalBytes {
		if p.blockOffset >= int64(len(p.currentBlock)) {
			p.currentBlock = nil
			select {
			case block, ok := <-p.blockQueue:
				if !ok {
					if p.bytesRead >= p.totalBytes {
						return written, nil
					}
					return written, ErrPipeDrained
				}
				p.currentBlock = block
				p.blockOffset = 0
			case <-p.ctx.Done():
				return written, p.ctx.Err()
			}
		}

		chunk := p.currentBlock[p.blockOffset:]
		if remaining := p.totalBytes - p.bytesRead; int64(len(chunk)) > remaining {
			chunk = chunk[:remaining]
		}
		if len(chunk) == 0 {
			p.currentBlock = nil
			continue
		}

		n, err := w.Write(chunk)
		p.blockOffset += int64(n)
		p.bytesRead += int64(n)
		written += int64(n)
		if p.blockOffset >= int64(len(p.currentBlock)) {
			p.currentBlock = nil
		}
		if err != nil {
			return written, err
		}
		if n < len(chunk) {
			return written, io.ErrShortWrite
		}
	}
	p.currentBlock = nil
	return written, nil
}

// Close implements io.Closer.
// it cancels prefetching and releases resources.
func (p *StreamPipe) Close() error {
	p.closeOnce.Do(func() {
		p.cancel()
	})
	return nil
}

// prefetch runs in a goroutine, fetching blocks concurrently and sending to blockQueue.
func (p *StreamPipe) prefetch() {
	defer close(p.blockQueue)

	// calc block boundaries
	alignedStart := p.start - (p.start % p.blockSize)
	leftTrim := p.start - alignedStart
	rightTrim := (p.end % p.blockSize) + 1
	totalBlocks := int((p.end - alignedStart + p.blockSize) / p.blockSize)

	currentBlock := 0
	offset := alignedStart

	for currentBlock < totalBlocks {
		// check for cancellation
		select {
		case <-p.ctx.Done():
			return
		default:
		}

		// fetch a batch of blocks concurrently
		batchSize := min(config.ValueOf.StreamConcurrency, totalBlocks-currentBlock)
		blocks := make([][]byte, batchSize)

		var wg sync.WaitGroup
		var fetchErr error
		var errMu sync.Mutex

		for i := range batchSize {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()

				blockNum := currentBlock + idx
				blockOffset := offset + int64(idx)*p.blockSize

				data, err := p.downloadBlockWithRetry(blockOffset)
				dataLen := int64(len(data))

				if err != nil {
					errMu.Lock()
					if fetchErr == nil {
						fetchErr = err
					}
					errMu.Unlock()
					return
				}

				// trim first/last block to exact range
				if totalBlocks == 1 {
					if dataLen < rightTrim {
						rightTrim = dataLen
					}
					if leftTrim > dataLen {
						leftTrim = dataLen
					}
					data = data[leftTrim:rightTrim]
				} else if blockNum == 0 {
					if leftTrim > dataLen {
						leftTrim = dataLen
					}
					data = data[leftTrim:]
				} else if blockNum == totalBlocks-1 {
					if dataLen > rightTrim {
						data = data[:rightTrim]
					}
				}

				blocks[idx] = data
			}(i)
		}

		wg.Wait()

		// handle errors
		// ignore context cancellation cuz it's expected on disconnect
		if fetchErr != nil {
			if p.ctx.Err() == nil {
				p.log.Error("block download failed", zap.Error(fetchErr))
			}
			return
		}

		// send blocks to queue in order
		for _, block := range blocks {
			if block == nil {
				// a fetch failure that wasn't captured, should not happen but just in case.
				p.log.Error("unexpected nil block in batch, aborting prefetch")
				return
			}
			select {
			case p.blockQueue <- block:
			case <-p.ctx.Done():
				return
			}
		}

		currentBlock += batchSize
		offset += p.blockSize * int64(batchSize)
	}
}

// downloadBlockWithRetry fetches a block with exponential backoff and FLOOD_WAIT awareness.
func (p *StreamPipe) downloadBlockWithRetry(offset int64) ([]byte, error) {
	var lastErr error

	backoff := 100 * time.Millisecond   // initial backoff = 100ms
	const maxBackoff = 15 * time.Second // max backoff = 15s

	maxRetries := config.ValueOf.StreamMaxRetries
	if maxRetries <= 0 {
		maxRetries = 3
	}
	timeoutSec := config.ValueOf.StreamTimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	fetch := p.fetchFunc
	if fetch == nil {
		fetch = p.downloadBlock
	}

	for attempt := 0; attempt < maxRetries; attempt++ {
		// check context before each attempt
		if p.ctx.Err() != nil {
			return nil, p.ctx.Err()
		}

		usedClient, _ := p.getTarget()
		ctx, cancel := context.WithTimeout(p.ctx, time.Duration(timeoutSec)*time.Second)
		data, err := utils.TimeFuncWithResult(p.log, "downloadBlock", func() ([]byte, error) {
			return fetch(ctx, offset)
		})
		cancel()

		if err == nil {
			return data, nil
		}

		lastErr = err

		// don't retry on context cancellation
		if p.ctx.Err() != nil {
			return nil, p.ctx.Err()
		}

		// no point sleeping after the final attempt
		if attempt == maxRetries-1 {
			break
		}

		// If the worker's MTProto engine died, switch immediately to a healthy worker.
		if utils.IsDeadEngineError(err) {
			fCtx, fCancel := context.WithTimeout(p.ctx, 10*time.Second)
			switched := p.tryFailover(fCtx, usedClient, err)
			fCancel()
			if switched {
				continue
			}
		}

		waitDur := backoff
		if floodDur, isFlood := tgerr.AsFloodWait(err); isFlood {
			waitDur = floodDur + 100*time.Millisecond
			if waitDur > maxBackoff {
				return nil, fmt.Errorf("%w: %v", ErrMaxRetriesExceeded, lastErr)
			}
		} else {
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
		}

		timer := time.NewTimer(waitDur)
		select {
		case <-timer.C:
		case <-p.ctx.Done():
			timer.Stop()
			return nil, p.ctx.Err()
		}
	}

	return nil, fmt.Errorf("%w: %v", ErrMaxRetriesExceeded, lastErr)
}

// downloadBlock fetches a single block from Telegram.
func (p *StreamPipe) downloadBlock(ctx context.Context, offset int64) ([]byte, error) {
	p.log.Debug("Downloading block", zap.Int64("offset", offset), zap.Int64("blockSize", p.blockSize))
	client, location := p.getTarget()
	res, err := client.API().UploadGetFile(ctx, &tg.UploadGetFileRequest{
		Offset:   offset,
		Limit:    int(p.blockSize),
		Location: location,
	})

	if err != nil {
		return nil, err
	}

	switch result := res.(type) {
	case *tg.UploadFile:
		return result.Bytes, nil
	case *tg.UploadFileCDNRedirect:
		// handle CDN redirect if needed (not implemented here, but could be added)
		// https://core.telegram.org/cdn
		return nil, fmt.Errorf("CDN redirect not supported in this implementation (redirect to DC %d)", result.DCID)
	default:
		return nil, fmt.Errorf("unexpected response type: %T", res)
	}
}
