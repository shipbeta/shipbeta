// Package storage keeps build files on local disk or any S3-compatible service.
package storage

import (
	"context"
	"errors"
	"io"
	"mime"
	"strings"
	"time"
)

var (
	ErrNotFound    = errors.New("object not found")
	ErrInvalidPart = errors.New("uploaded parts do not match")
)

// MinPartSize is the smallest part S3 and R2 accept, except for the last part.
const MinPartSize = 5 << 20

// MaxParts is the S3 and R2 limit.
const MaxParts = 10_000

type Part struct {
	Number int32
	ETag   string
}

type Download struct {
	Filename    string
	ContentType string
	TTL         time.Duration
}

// Storage is implemented by Local and S3. Clients transfer files directly using
// the returned URLs, so both drivers share one upload protocol.
type Storage interface {
	CreateMultipart(ctx context.Context, key, contentType string) (uploadID string, err error)
	// PartURL returns a URL that accepts one PUT of exactly size bytes. The
	// response carries the ETag that CompleteMultipart needs.
	PartURL(ctx context.Context, key, uploadID string, number int32, size int64, ttl time.Duration) (string, error)
	CompleteMultipart(ctx context.Context, key, uploadID string, parts []Part) error
	AbortMultipart(ctx context.Context, key, uploadID string) error

	Put(ctx context.Context, key, contentType string, body io.ReadSeeker, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Size(ctx context.Context, key string) (int64, error)
	Delete(ctx context.Context, key string) error
	DownloadURL(ctx context.Context, key string, d Download) (string, error)
}

// PartSize picks one size for every part (R2 requires equal parts), growing it
// for files that would otherwise need too many.
func PartSize(total int64) int64 {
	const preferred = 16 << 20
	size := int64(preferred)
	for total > size*MaxParts {
		size *= 2
	}
	return size
}

// PartCount returns how many parts total needs at the given part size.
func PartCount(total, partSize int64) int32 {
	return int32((total + partSize - 1) / partSize)
}

func attachment(filename string) string {
	filename = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return '_'
		}
		return r
	}, filename)
	if v := mime.FormatMediaType("attachment", map[string]string{"filename": filename}); v != "" {
		return v
	}
	return "attachment"
}
