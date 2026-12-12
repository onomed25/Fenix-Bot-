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
