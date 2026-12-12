package cache

import (
	"EverythingSuckz/fsb/internal/types"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"go.uber.org/zap"
)

func sampleFile() *types.File {
	return &types.File{
		Location: &tg.InputDocumentFileLocation{
			ID:            123456789,
			AccessHash:    987654321,
			FileReference: []byte{1, 2, 3, 4, 5, 6, 7, 8},
		},
		FileSize: 2157544943,
		FileName: "Filme.Exemplo.2026.1080p.DUAL.mkv",
		MimeType: "video/x-matroska",
		ID:       123456789,
	}
}

func TestCacheSetGetDelete(t *testing.T) {
	InitCache(zap.NewNop())
	c := GetCache()
	want := sampleFile()

	if err := c.Set("file:43324:1", want, 60); err != nil {
		t.Fatalf("Set failed: %v", err)
	}

	var got types.File
	if err := c.Get("file:43324:1", &got); err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.ID != want.ID || got.FileSize != want.FileSize || got.FileName != want.FileName || got.MimeType != want.MimeType {
		t.Fatalf("mismatch: got=%+v want=%+v", got, want)
	}
	loc, ok := got.Location.(*tg.InputDocumentFileLocation)
	if !ok || loc.ID != 123456789 || loc.AccessHash != 987654321 {
		t.Fatalf("location mismatch: %#v", got.Location)
	}

	if err := c.Delete("file:43324:1"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if err := c.Get("file:43324:1", &got); err == nil {
		t.Fatal("expected error after Delete, got nil")
	}
}

func TestCacheExpiration(t *testing.T) {
	InitCache(zap.NewNop())
	c := GetCache()
	if err := c.Set("file:expire:1", sampleFile(), 1); err != nil {
		t.Fatalf("Set failed: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	var got types.File
	if err := c.Get("file:expire:1", &got); err == nil {
		t.Fatal("expected expired entry error, got nil")
	}
}

func BenchmarkCacheGet(b *testing.B) {
	InitCache(zap.NewNop())
	c := GetCache()
	_ = c.Set("file:43324:1", sampleFile(), 3600)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var got types.File
		if err := c.Get("file:43324:1", &got); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCacheGetParallel(b *testing.B) {
	InitCache(zap.NewNop())
	c := GetCache()
	_ = c.Set("file:43324:1", sampleFile(), 3600)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			var got types.File
			if err := c.Get("file:43324:1", &got); err != nil {
				b.Fatal(err)
			}
		}
	})
}
