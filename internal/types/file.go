package types

import (
	"crypto/md5"
	"encoding/hex"
	"io"
	"strconv"

	"github.com/gotd/td/tg"
)

type File struct {
	Location tg.InputFileLocationClass
	FileSize int64
	FileName string
	MimeType string
	ID       int64
	FullHash string
}

func (f *File) EnsureHash() string {
	if f.FullHash == "" {
		f.FullHash = (&HashableFileStruct{
			FileName: f.FileName,
			FileSize: f.FileSize,
			MimeType: f.MimeType,
			FileID:   f.ID,
		}).Pack()
	}
	return f.FullHash
}

type HashableFileStruct struct {
	FileName string
	FileSize int64
	MimeType string
	FileID   int64
}

func (f *HashableFileStruct) Pack() string {
	hasher := md5.New()
	var numBuf [24]byte
	_, _ = io.WriteString(hasher, f.FileName)
	_, _ = hasher.Write(strconv.AppendInt(numBuf[:0], f.FileSize, 10))
	_, _ = io.WriteString(hasher, f.MimeType)
	_, _ = hasher.Write(strconv.AppendInt(numBuf[:0], f.FileID, 10))
	var sum [md5.Size]byte
	return hex.EncodeToString(hasher.Sum(sum[:0]))
}
