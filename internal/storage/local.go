package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/shipbeta/shipbeta/internal/signing"
)

// RoutePrefix is where Handler must be mounted.
const RoutePrefix = "/storage/"

// Local stores files in a directory. Its URLs point back at this server and are
// signed, mirroring how presigned S3 URLs behave.
//
// All access goes through os.Root, so no key can reach outside the directory.
type Local struct {
	root      *os.Root
	publicURL string
	signer    *signing.Signer
}

type localTicket struct {
	Op          string `json:"o"` // "put" or "get"
	Key         string `json:"k"`
	UploadID    string `json:"u,omitempty"`
	Part        int32  `json:"p,omitempty"`
	Size        int64  `json:"s,omitempty"`
	Filename    string `json:"f,omitempty"`
	ContentType string `json:"c,omitempty"`
}

func NewLocal(dir, publicURL string, secret []byte) (*Local, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	for _, d := range []string{"objects", "multipart"} {
		if err := root.MkdirAll(d, 0o750); err != nil {
			return nil, err
		}
	}
	return &Local{root: root, publicURL: publicURL, signer: signing.New(secret, "local-storage")}, nil
}

func objectPath(key string) string { return path.Join("objects", key) }
func partPath(uploadID string, n int32) string {
	return path.Join("multipart", uploadID, fmt.Sprintf("%05d", n))
}

func validUploadID(id string) bool {
	b, err := hex.DecodeString(id)
	return err == nil && len(b) == 16
}

func (l *Local) CreateMultipart(_ context.Context, _, _ string) (string, error) {
	id := make([]byte, 16)
	rand.Read(id)
	uploadID := hex.EncodeToString(id)
	return uploadID, l.root.Mkdir(path.Join("multipart", uploadID), 0o750)
}

func (l *Local) url(t localTicket, ttl time.Duration) (string, error) {
	token, err := l.signer.Sign(t, ttl)
	if err != nil {
		return "", err
	}
	return l.publicURL + RoutePrefix + url.PathEscape(token), nil
}

func (l *Local) PartURL(_ context.Context, key, uploadID string, number int32, size int64, ttl time.Duration) (string, error) {
	return l.url(localTicket{Op: "put", Key: key, UploadID: uploadID, Part: number, Size: size}, ttl)
}

func (l *Local) DownloadURL(_ context.Context, key string, d Download) (string, error) {
	return l.url(localTicket{Op: "get", Key: key, Filename: d.Filename, ContentType: d.ContentType}, d.TTL)
}

// writeAtomic streams into a temporary file and renames it, so readers never
// see a partial file. It returns the content hash.
func (l *Local) writeAtomic(dest string, write func(io.Writer) error) (string, error) {
	if err := l.root.MkdirAll(path.Dir(dest), 0o750); err != nil {
		return "", err
	}
	tmp := dest + ".tmp-" + rand.Text()
	f, err := l.root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	err = write(io.MultiWriter(f, h))
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = l.root.Rename(tmp, dest)
	}
	if err != nil {
		l.root.Remove(tmp)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyExactly(w io.Writer, r io.Reader, size int64) error {
	n, err := io.Copy(w, io.LimitReader(r, size+1))
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%w: expected %d bytes, got %d", ErrInvalidPart, size, n)
	}
	return nil
}

func (l *Local) CompleteMultipart(_ context.Context, key, uploadID string, parts []Part) error {
	if !validUploadID(uploadID) {
		return ErrNotFound
	}
	if len(parts) == 0 {
		return ErrInvalidPart
	}
	_, err := l.writeAtomic(objectPath(key), func(w io.Writer) error {
		for i, p := range parts {
			if p.Number != int32(i+1) {
				return ErrInvalidPart
			}
			f, err := l.root.Open(partPath(uploadID, p.Number))
			if errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("%w: part %d is missing", ErrInvalidPart, p.Number)
			} else if err != nil {
				return err
			}
			h := sha256.New()
			_, err = io.Copy(io.MultiWriter(w, h), f)
			f.Close()
			if err != nil {
				return err
			}
			if hex.EncodeToString(h.Sum(nil)) != strings.Trim(p.ETag, `"`) {
				return fmt.Errorf("%w: part %d has a different checksum", ErrInvalidPart, p.Number)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return l.root.RemoveAll(path.Join("multipart", uploadID))
}

func (l *Local) AbortMultipart(_ context.Context, _, uploadID string) error {
	if !validUploadID(uploadID) {
		return nil
	}
	return l.root.RemoveAll(path.Join("multipart", uploadID))
}

func (l *Local) Put(_ context.Context, key, _ string, body io.ReadSeeker, size int64) error {
	_, err := l.writeAtomic(objectPath(key), func(w io.Writer) error { return copyExactly(w, body, size) })
	return err
}

func (l *Local) Get(_ context.Context, key string) (io.ReadCloser, error) {
	f, err := l.root.Open(objectPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	return f, nil
}

func (l *Local) Size(_ context.Context, key string) (int64, error) {
	fi, err := l.root.Stat(objectPath(key))
	if errors.Is(err, fs.ErrNotExist) {
		return 0, ErrNotFound
	} else if err != nil {
		return 0, err
	}
	return fi.Size(), nil
}

func (l *Local) Delete(_ context.Context, key string) error {
	if err := l.root.Remove(objectPath(key)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// ServeHTTP answers the signed URLs made by PartURL and DownloadURL.
func (l *Local) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, err := url.PathUnescape(strings.TrimPrefix(r.URL.EscapedPath(), RoutePrefix))
	var t localTicket
	if err != nil || l.signer.Verify(token, &t) != nil {
		http.Error(w, "This link is invalid or has expired.", http.StatusForbidden)
		return
	}
	switch {
	case t.Op == "put" && r.Method == http.MethodPut:
		l.servePut(w, r, t)
	case t.Op == "get" && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		l.serveGet(w, r, t)
	default:
		http.Error(w, "Method not allowed.", http.StatusMethodNotAllowed)
	}
}

func (l *Local) servePut(w http.ResponseWriter, r *http.Request, t localTicket) {
	// The directory disappears once the upload is completed or aborted.
	if _, err := l.root.Stat(path.Join("multipart", t.UploadID)); err != nil || !validUploadID(t.UploadID) {
		http.Error(w, "This upload no longer exists.", http.StatusNotFound)
		return
	}
	etag, err := l.writeAtomic(partPath(t.UploadID, t.Part), func(dst io.Writer) error {
		return copyExactly(dst, r.Body, t.Size)
	})
	if errors.Is(err, ErrInvalidPart) {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	} else if err != nil {
		http.Error(w, "Could not store this part.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("ETag", `"`+etag+`"`)
	w.WriteHeader(http.StatusOK)
}

func (l *Local) serveGet(w http.ResponseWriter, r *http.Request, t localTicket) {
	f, err := l.root.Open(objectPath(t.Key))
	if err != nil {
		http.Error(w, "File not found.", http.StatusNotFound)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		http.Error(w, "File not found.", http.StatusNotFound)
		return
	}
	h := w.Header()
	h.Set("Content-Type", t.ContentType)
	h.Set("Content-Disposition", attachment(t.Filename))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, "", fi.ModTime(), f) // supports resuming downloads
}
