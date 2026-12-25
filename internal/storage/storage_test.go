package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shipbeta/shipbeta/internal/config"
)

func TestLocal(t *testing.T) {
	var l *Local
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { l.ServeHTTP(w, r) }))
	defer srv.Close()
	var err error
	if l, err = NewLocal(t.TempDir(), srv.URL, []byte(strings.Repeat("k", 32))); err != nil {
		t.Fatal(err)
	}
	suite(t, l)

	t.Run("keys cannot leave the folder", func(t *testing.T) {
		if err := l.Put(t.Context(), "../../escape", "", strings.NewReader("x"), 1); err == nil {
			t.Error("wrote outside the storage folder")
		}
	})
	t.Run("URLs are tied to their purpose", func(t *testing.T) {
		l.Put(t.Context(), "a", "", strings.NewReader("x"), 1)
		u, _ := l.DownloadURL(t.Context(), "a", Download{Filename: "a", TTL: time.Minute})
		if code, _ := put(t, u, []byte("y")); code != http.StatusMethodNotAllowed {
			t.Errorf("PUT to a download URL = %d", code)
		}
	})
}

// TestS3 runs against any S3-compatible bucket:
//
//	SHIPBETA_TEST_S3_ENDPOINT, _BUCKET, _ACCESS_KEY, _SECRET_KEY, _REGION
func TestS3(t *testing.T) {
	env := func(k string) string { return os.Getenv("SHIPBETA_TEST_S3_" + k) }
	if env("BUCKET") == "" {
		t.Skip("SHIPBETA_TEST_S3_BUCKET is not set")
	}
	region := env("REGION")
	if region == "" {
		region = "auto"
	}
	suite(t, NewS3(config.S3{Endpoint: env("ENDPOINT"), Region: region, Bucket: env("BUCKET"),
		AccessKey: env("ACCESS_KEY"), SecretKey: env("SECRET_KEY"), UsePathStyle: true}))
}

func put(t *testing.T, url string, body []byte) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	return res.StatusCode, res.Header.Get("ETag")
}

func suite(t *testing.T, s Storage) {
	ctx := context.Background()
	prefix := "shipbeta-test/" + rand.Text() + "/"
	data := make([]byte, MinPartSize+1234)
	rand.Read(data)
	first, last := data[:MinPartSize], data[MinPartSize:]

	begin := func(t *testing.T, key string) (string, func(n int32, size int) string) {
		t.Helper()
		id, err := s.CreateMultipart(ctx, key, "application/octet-stream")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.AbortMultipart(ctx, key, id); s.Delete(ctx, key) })
		return id, func(n int32, size int) string {
			u, err := s.PartURL(ctx, key, id, n, int64(size), time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			return u
		}
	}

	t.Run("multipart upload through signed URLs", func(t *testing.T) {
		key := prefix + "multi.bin"
		id, url := begin(t, key)
		code2, tag2 := put(t, url(2, len(last)), last) // out of order on purpose
		code1, tag1 := put(t, url(1, len(first)), first)
		if code1 != 200 || code2 != 200 || tag1 == "" || tag2 == "" {
			t.Fatalf("part uploads: %d %q, %d %q", code1, tag1, code2, tag2)
		}
		if err := s.CompleteMultipart(ctx, key, id, []Part{{1, tag1}, {2, tag2}}); err != nil {
			t.Fatal(err)
		}
		if n, err := s.Size(ctx, key); err != nil || n != int64(len(data)) {
			t.Fatalf("size = %d, %v", n, err)
		}
		rc, err := s.Get(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		defer rc.Close()
		if got, _ := io.ReadAll(rc); !bytes.Equal(got, data) {
			t.Error("content changed")
		}
	})

	t.Run("a part of the wrong size is refused", func(t *testing.T) {
		_, url := begin(t, prefix+"size.bin")
		if code, _ := put(t, url(1, 10), []byte("far more than ten bytes")); code < 400 {
			t.Errorf("status = %d", code)
		}
	})

	t.Run("a wrong checksum is refused", func(t *testing.T) {
		key := prefix + "etag.bin"
		id, url := begin(t, key)
		put(t, url(1, 5), []byte("hello"))
		if err := s.CompleteMultipart(ctx, key, id, []Part{{1, `"00000000000000000000000000000000"`}}); err == nil {
			t.Error("completed with a wrong ETag")
		}
	})

	t.Run("an aborted upload cannot be completed", func(t *testing.T) {
		key := prefix + "abort.bin"
		id, url := begin(t, key)
		_, tag := put(t, url(1, 5), []byte("hello"))
		if err := s.AbortMultipart(ctx, key, id); err != nil {
			t.Fatal(err)
		}
		if err := s.CompleteMultipart(ctx, key, id, []Part{{1, tag}}); err == nil {
			t.Error("completed after abort")
		}
	})

	t.Run("download", func(t *testing.T) {
		key := prefix + "d.apk"
		if err := s.Put(ctx, key, "application/octet-stream", bytes.NewReader([]byte("0123456789")), 10); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Delete(ctx, key) })
		u, err := s.DownloadURL(ctx, key, Download{Filename: "Café 1.0.apk", ContentType: "application/vnd.android.package-archive", TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		req.Header.Set("Range", "bytes=2-4") // phones resume interrupted downloads
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if b, _ := io.ReadAll(res.Body); res.StatusCode != 206 || string(b) != "234" {
			t.Errorf("range: %d %q", res.StatusCode, b)
		}
		if ct := res.Header.Get("Content-Type"); ct != "application/vnd.android.package-archive" {
			t.Errorf("content type = %q", ct)
		}
		if _, p, err := mime.ParseMediaType(res.Header.Get("Content-Disposition")); err != nil || p["filename"] != "Café 1.0.apk" {
			t.Errorf("disposition = %q", res.Header.Get("Content-Disposition"))
		}
		res, err = http.Get(strings.Replace(u, "d.apk", "e.apk", 1) + "x")
		if err == nil {
			res.Body.Close()
			if res.StatusCode < 400 {
				t.Errorf("a changed URL returned %d", res.StatusCode)
			}
		}
	})

	t.Run("missing objects", func(t *testing.T) {
		if _, err := s.Get(ctx, prefix+"none"); !errors.Is(err, ErrNotFound) {
			t.Errorf("get: %v", err)
		}
		if _, err := s.Size(ctx, prefix+"none"); !errors.Is(err, ErrNotFound) {
			t.Errorf("size: %v", err)
		}
		if err := s.Delete(ctx, prefix+"none"); err != nil {
			t.Errorf("delete: %v", err)
		}
	})
}

func TestPartSize(t *testing.T) {
	for _, total := range []int64{1, 16 << 20, 16<<20 + 1, 1 << 40} {
		size := PartSize(total)
		n := PartCount(total, size)
		if size < MinPartSize || n < 1 || n > MaxParts || int64(n)*size < total || int64(n-1)*size >= total {
			t.Errorf("total %d: %d parts of %d", total, n, size)
		}
	}
}
