// Package builds takes uploaded files and turns them into installable builds.
package builds

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

const (
	uploadTTL     = 24 * time.Hour
	processTTL    = 15 * time.Minute
	maxConcurrent = 2 // each job may use a few hundred MB
)

// Error is safe to show to API clients.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

var ErrUploadClosed = &Error{"This upload doesn't exist, has expired or was already finished."}

type Service struct {
	Store    *store.Store
	Storage  storage.Storage
	TempDir  string
	MaxBytes int64
	Log      *slog.Logger

	slots chan struct{}
	wg    sync.WaitGroup
	ctx   context.Context
	stop  context.CancelFunc
}

func New(st *store.Store, files storage.Storage, tempDir string, maxBytes int64, log *slog.Logger) *Service {
	ctx, stop := context.WithCancel(context.Background())
	return &Service{Store: st, Storage: files, TempDir: tempDir, MaxBytes: maxBytes, Log: log,
		slots: make(chan struct{}, maxConcurrent), ctx: ctx, stop: stop}
}

// Resume restarts processing that a previous shutdown interrupted.
func (s *Service) Resume(ctx context.Context) error {
	pending, err := s.Store.ProcessingBuilds(ctx)
	for _, b := range pending {
		s.enqueue(b)
	}
	return err
}

// Close stops processing. Unfinished builds continue on the next start.
func (s *Service) Close() { s.stop(); s.wg.Wait() }

type UploadPart struct {
	Number int32
	Size   int64
	URL    string
}

func (s *Service) checkSize(size int64) error {
	if size <= 0 {
		return &Error{"The file is empty."}
	}
	if size > s.MaxBytes {
		return &Error{fmt.Sprintf("The file is larger than the %d MB limit.", s.MaxBytes>>20)}
	}
	return nil
}

func fileKey(org, id uuid.UUID) string { return fmt.Sprintf("orgs/%s/builds/%s/app", org, id) }
func iconKey(org, id uuid.UUID) string { return fmt.Sprintf("orgs/%s/builds/%s/icon.png", org, id) }

func (s *Service) StartUpload(ctx context.Context, org uuid.UUID, fileName, notes string, size int64) (store.Upload, []UploadPart, error) {
	if err := s.checkSize(size); err != nil {
		return store.Upload{}, nil, err
	}
	id := store.NewID() // becomes the build ID too
	key := fileKey(org, id)
	uploadID, err := s.Storage.CreateMultipart(ctx, key, "application/octet-stream")
	if err != nil {
		return store.Upload{}, nil, fmt.Errorf("start upload: %w", err)
	}
	partSize := storage.PartSize(size)
	parts := make([]UploadPart, storage.PartCount(size, partSize))
	for i := range parts {
		p := UploadPart{Number: int32(i + 1), Size: min(partSize, size-int64(i)*partSize)}
		if p.URL, err = s.Storage.PartURL(ctx, key, uploadID, p.Number, p.Size, uploadTTL); err != nil {
			break
		}
		parts[i] = p
	}
	var u store.Upload
	if err == nil {
		u, err = s.Store.CreateUpload(ctx, store.CreateUploadParams{
			ID: id, OrgID: org, FileName: fileName, Notes: notes, SizeBytes: size, PartSize: partSize,
			StorageKey: key, StorageUploadID: uploadID, ExpiresAt: time.Now().Add(uploadTTL),
		})
	}
	if err != nil {
		s.Storage.AbortMultipart(context.WithoutCancel(ctx), key, uploadID)
		return store.Upload{}, nil, err
	}
	return u, parts, nil
}

func (s *Service) CompleteUpload(ctx context.Context, org, id uuid.UUID, parts []storage.Part) (store.Build, error) {
	u, err := s.Store.ClaimUpload(ctx, store.ClaimUploadParams{OrgID: org, ID: id, Status: "completing"})
	if store.IsNotFound(err) {
		return store.Build{}, ErrUploadClosed
	} else if err != nil {
		return store.Build{}, err
	}
	// From here on a client that disconnects must not leave things half done.
	ctx = context.WithoutCancel(ctx)
	setStatus := func(status string) error {
		return s.Store.SetUploadStatus(ctx, store.SetUploadStatusParams{OrgID: org, ID: id, Status: status})
	}

	if want := storage.PartCount(u.SizeBytes, u.PartSize); int32(len(parts)) != want {
		setStatus("open")
		return store.Build{}, &Error{fmt.Sprintf("Expected %d parts, got %d.", want, len(parts))}
	}
	if err := s.Storage.CompleteMultipart(ctx, u.StorageKey, u.StorageUploadID, parts); err != nil {
		setStatus("open") // the client may upload the bad part again and retry
		if errors.Is(err, storage.ErrInvalidPart) || errors.Is(err, storage.ErrNotFound) {
			return store.Build{}, &Error{"The uploaded parts are incomplete or damaged. Upload them again."}
		}
		return store.Build{}, fmt.Errorf("complete upload: %w", err)
	}
	size, err := s.Storage.Size(ctx, u.StorageKey)
	if err == nil && size != u.SizeBytes {
		err = &Error{fmt.Sprintf("Expected %d bytes, received %d.", u.SizeBytes, size)}
	}
	if err != nil {
		s.Storage.Delete(ctx, u.StorageKey)
		setStatus("aborted")
		return store.Build{}, err
	}
	var b store.Build
	err = s.Store.InTx(ctx, func(q *store.Queries) error {
		if b, err = q.CreateBuild(ctx, store.CreateBuildParams{ID: u.ID, OrgID: org, FileName: u.FileName,
			StorageKey: u.StorageKey, SizeBytes: size, Notes: u.Notes}); err != nil {
			return err
		}
		return q.SetUploadStatus(ctx, store.SetUploadStatusParams{OrgID: org, ID: id, Status: "completed"})
	})
	if err != nil {
		return store.Build{}, err
	}
	s.enqueue(b)
	return b, nil
}

func (s *Service) AbortUpload(ctx context.Context, org, id uuid.UUID) error {
	u, err := s.Store.ClaimUpload(ctx, store.ClaimUploadParams{OrgID: org, ID: id, Status: "aborted"})
	if store.IsNotFound(err) {
		return ErrUploadClosed
	} else if err != nil {
		return err
	}
	return s.Storage.AbortMultipart(ctx, u.StorageKey, u.StorageUploadID)
}

// UploadStream accepts a whole file in one request, for plain curl.
func (s *Service) UploadStream(ctx context.Context, org uuid.UUID, fileName, notes string, body io.Reader) (store.Build, error) {
	tmp, err := os.CreateTemp(s.TempDir, "shipbeta-upload-*")
	if err != nil {
		return store.Build{}, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	size, err := io.Copy(tmp, io.LimitReader(body, s.MaxBytes+1))
	if err != nil {
		return store.Build{}, &Error{"The upload was interrupted."}
	}
	if err := s.checkSize(size); err != nil {
		return store.Build{}, err
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return store.Build{}, err
	}
	id := store.NewID()
	key := fileKey(org, id)
	if err := s.Storage.Put(ctx, key, "application/octet-stream", tmp, size); err != nil {
		return store.Build{}, fmt.Errorf("store upload: %w", err)
	}
	b, err := s.Store.CreateBuild(ctx, store.CreateBuildParams{ID: id, OrgID: org, FileName: fileName,
		StorageKey: key, SizeBytes: size, Notes: notes})
	if err != nil {
		s.Storage.Delete(context.WithoutCancel(ctx), key)
		return store.Build{}, err
	}
	s.enqueue(b)
	return b, nil
}

func (s *Service) enqueue(b store.Build) {
	s.wg.Go(func() {
		select {
		case s.slots <- struct{}{}:
			defer func() { <-s.slots }()
		case <-s.ctx.Done():
			return
		}
		ctx, cancel := context.WithTimeout(s.ctx, processTTL)
		defer cancel()
		err := s.process(ctx, b)
		if err == nil || s.ctx.Err() != nil { // on shutdown, leave it for Resume
			return
		}
		msg := "Something went wrong while processing this build. Try uploading it again."
		var pe *parser.Error
		if errors.As(err, &pe) {
			msg = pe.Msg
		} else {
			s.Log.Error("processing build", "build", b.ID, "err", err)
		}
		ctx, cancel = context.WithTimeout(context.WithoutCancel(s.ctx), 30*time.Second)
		defer cancel()
		if err := s.Store.MarkBuildFailed(ctx, store.MarkBuildFailedParams{OrgID: b.OrgID, ID: b.ID, Error: msg}); err != nil {
			s.Log.Error("marking build failed", "build", b.ID, "err", err)
		}
	})
}

func (s *Service) process(ctx context.Context, b store.Build) error {
	src, err := s.Storage.Get(ctx, b.StorageKey)
	if err != nil {
		return err
	}
	defer src.Close()
	tmp, err := os.CreateTemp(s.TempDir, "shipbeta-build-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmp, h), src)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	info, err := parser.ParseFile(ctx, tmp.Name())
	if err != nil {
		return err
	}
	icon := ""
	if len(info.IconPNG) > 0 {
		icon = iconKey(b.OrgID, b.ID)
		if err := s.Storage.Put(ctx, icon, "image/png", bytes.NewReader(info.IconPNG), int64(len(info.IconPNG))); err != nil {
			return err
		}
	}
	var expires *time.Time
	if !info.ProfileExpires.IsZero() {
		expires = &info.ProfileExpires
	}
	return s.Store.InTx(ctx, func(q *store.Queries) error {
		app, err := q.UpsertApp(ctx, store.UpsertAppParams{ID: store.NewID(), OrgID: b.OrgID,
			Platform: string(info.Platform), BundleID: info.BundleID, Name: info.Name})
		if err != nil {
			return err
		}
		if _, err := q.MarkBuildReady(ctx, store.MarkBuildReadyParams{
			OrgID: b.OrgID, ID: b.ID, AppID: &app.ID, Sha256: hex.EncodeToString(h.Sum(nil)), IconKey: icon,
			Name: info.Name, Version: info.Version, BuildNumber: info.BuildNumber, MinOs: info.MinOS,
			Signing: string(info.Signing), TeamName: info.TeamName, ProfileExpiresAt: expires,
		}); err != nil {
			return err
		}
		if len(info.DeviceIDs) == 0 {
			return nil
		}
		return q.AddBuildDevices(ctx, store.AddBuildDevicesParams{OrgID: b.OrgID, BuildID: b.ID, DeviceIds: info.DeviceIDs})
	})
}
