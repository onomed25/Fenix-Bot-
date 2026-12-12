package utils

import (
	"os"
	"path/filepath"
	"testing"

	"go.uber.org/zap"
)

func BenchmarkProdDebugLoggingHotPath(b *testing.B) {
	origDir, err := os.Getwd()
	if err != nil {
		b.Fatal(err)
	}
	tmpDir := b.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		b.Fatal(err)
	}
	defer func() {
		_ = os.Chdir(origDir)
	}()

	InitLogger(false)
	log := Logger.Named("routes.Stream.StreamPipe")

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		log.Sugar().Debugf("Downloading block at offset %d (block size: %d)", int64(i)*1048576, 1048576)
		_, _ = TimeFuncWithResult(log, "downloadBlock", func() (int, error) {
			return 1048576, nil
		})
	}
	b.StopTimer()
	_ = Logger.Sync()

	info, err := os.Stat(filepath.Join(tmpDir, "logs", "app.log"))
	if err == nil {
		b.ReportMetric(float64(info.Size())/float64(b.N), "log_bytes/op")
	} else {
		b.ReportMetric(0, "log_bytes/op")
	}
}

func TestProdLoggerDoesNotFloodDebugToDisk(t *testing.T) {
	origDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmpDir := t.TempDir()
	if err := os.Chdir(tmpDir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Chdir(origDir)
	}()

	InitLogger(false)
	log := Logger.Named("gotgproto.conn.mtproto")
	for i := 0; i < 100; i++ {
		log.Debug("Handle message", zap.Int("seq", i))
	}
	_ = Logger.Sync()

	info, err := os.Stat(filepath.Join(tmpDir, "logs", "app.log"))
	var sz int64
	if err == nil {
		sz = info.Size()
	}
	t.Logf("app.log bytes after 100 debug logs in prod mode: %d", sz)
	if sz != 0 {
		t.Fatalf("expected 0 bytes of debug logs written to disk in prod mode, got %d", sz)
	}
}
