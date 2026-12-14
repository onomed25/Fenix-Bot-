package types

import (
	"crypto/md5"
	"encoding/hex"
	"strconv"
	"testing"
)

func TestHashableFileStructPackExact(t *testing.T) {
	f := &HashableFileStruct{
		FileName: "Filme.Exemplo.2026.1080p.mkv",
		FileSize: 2157544943,
		MimeType: "video/x-matroska",
		FileID:   9876543210,
	}

	// Reference MD5 matching exact field order: FileName, FileSize, MimeType, FileID
	h := md5.New()
	h.Write([]byte(f.FileName))
	h.Write([]byte(strconv.FormatInt(f.FileSize, 10)))
	h.Write([]byte(f.MimeType))
	h.Write([]byte(strconv.FormatInt(f.FileID, 10)))
	want := hex.EncodeToString(h.Sum(nil))

	got := f.Pack()
	if got != want {
		t.Fatalf("Pack() = %q, want %q", got, want)
	}
}

func TestFileEnsureHashCachedZeroAlloc(t *testing.T) {
	file := &File{
		FileName: "Filme.Exemplo.2026.1080p.mkv",
		FileSize: 2157544943,
		MimeType: "video/x-matroska",
		ID:       9876543210,
	}
	want := (&HashableFileStruct{
		FileName: file.FileName,
		FileSize: file.FileSize,
		MimeType: file.MimeType,
		FileID:   file.ID,
	}).Pack()

	got := file.EnsureHash()
	if got != want {
		t.Fatalf("EnsureHash() = %q, want %q", got, want)
	}
	if file.FullHash != want {
		t.Fatalf("FullHash not stored: %q", file.FullHash)
	}

	allocs := testing.AllocsPerRun(100, func() {
		if h := file.EnsureHash(); h != want {
			t.Fatalf("cached EnsureHash() = %q, want %q", h, want)
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs for cached EnsureHash, got %v", allocs)
	}
}

func BenchmarkFileEnsureHashCached(b *testing.B) {
	file := &File{
		FileName: "Filme.Exemplo.2026.1080p.mkv",
		FileSize: 2157544943,
		MimeType: "video/x-matroska",
		ID:       9876543210,
	}
	file.EnsureHash()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = file.EnsureHash()
	}
}

func BenchmarkHashableFilePack(b *testing.B) {
	f := &HashableFileStruct{
		FileName: "Filme.Exemplo.2026.1080p.mkv",
		FileSize: 2157544943,
		MimeType: "video/x-matroska",
		FileID:   9876543210,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = f.Pack()
	}
}
