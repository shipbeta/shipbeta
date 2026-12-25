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
	"path/filepath"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/shipbeta/shipbeta/internal/notify"
	"github.com/shipbeta/shipbeta/internal/sandbox"
	"github.com/shipbeta/shipbeta/internal/storage"
	"github.com/shipbeta/shipbeta/internal/store"
)

const (
	uploadTTL      = 24 * time.Hour
	maxOpenUploads = 200 // for each organization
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
	Notify   *notify.Service
	// Reader is this program, which reads uploads in a process of its own.
	Reader string

	jobs *river.Client[pgx.Tx]
}

func New(st *store.Store, files storage.Storage, tempDir string, maxBytes int64, emails *notify.Service, log *slog.Logger) (*Service, error) {
	reader, err := os.Executable()
	if err != nil {
		return nil, err
	}
	s := &Service{Notify: emails, Reader: reader, Store: st, Storage: files, TempDir: tempDir, MaxBytes: maxBytes, Log: log}
	jobs, err := newJobs(s)
	if err != nil {
		return nil, err
	}
	s.jobs = jobs
	return s, nil
}

type UploadPart struct {
	Number int32
	Size   int64
	URL    string
}

// removeOldTempFiles clears what a crash left behind.
func (s *Service) removeOldTempFiles() {
	for _, pattern := range []string{"shipbeta-upload-*", "shipbeta-build-*"} {
		files, _ := filepath.Glob(filepath.Join(s.TempDir, pattern))
		for _, f := range files {
			if fi, err := os.Stat(f); err == nil && time.Since(fi.ModTime()) > time.Hour {
				os.Remove(f)
			}
		}
	}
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

func (s *Service) StartUpload(ctx context.Context, org uuid.UUID, user *uuid.UUID, fileName, notes string, size int64) (store.Upload, []UploadPart, error) {
	if err := s.checkSize(size); err != nil {
		return store.Upload{}, nil, err
	}
	if n, err := s.Store.CountOpenUploads(ctx, org); err != nil {
		return store.Upload{}, nil, err
	} else if n >= maxOpenUploads {
		return store.Upload{}, nil, &Error{"There are too many unfinished uploads. Wait for them to finish, or cancel some."}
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
			ID: id, OrgID: org, CreatedBy: user, FileName: fileName, Notes: notes, SizeBytes: size, PartSize: partSize,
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
	return s.createBuild(ctx, store.CreateBuildParams{ID: u.ID, OrgID: org, CreatedBy: u.CreatedBy, FileName: u.FileName,
		StorageKey: u.StorageKey, SizeBytes: size, Notes: u.Notes}, func(q *store.Queries) error {
		return q.SetUploadStatus(ctx, store.SetUploadStatusParams{OrgID: org, ID: id, Status: "completed"})
	})
}

// createBuild saves the build and queues its processing together, so neither
// can exist without the other.
func (s *Service) createBuild(ctx context.Context, p store.CreateBuildParams, also func(*store.Queries) error) (store.Build, error) {
	var b store.Build
	err := s.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) (err error) {
		if b, err = q.CreateBuild(ctx, p); err != nil {
			return err
		}
		if also != nil {
			if err := also(q); err != nil {
				return err
			}
		}
		_, err = s.jobs.InsertTx(ctx, tx, ProcessArgs{OrgID: b.OrgID, BuildID: b.ID}, nil)
		return err
	})
	return b, err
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
func (s *Service) UploadStream(ctx context.Context, org uuid.UUID, user *uuid.UUID, fileName, notes string, body io.Reader) (store.Build, error) {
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
	b, err := s.createBuild(ctx, store.CreateBuildParams{ID: id, OrgID: org, CreatedBy: user, FileName: fileName,
		StorageKey: key, SizeBytes: size, Notes: notes}, nil)
	if err != nil {
		s.Storage.Delete(context.WithoutCancel(ctx), key)
	}
	return b, err
}

// DeleteBuild removes a build and queues its files for deletion.
func (s *Service) DeleteBuild(ctx context.Context, org, id uuid.UUID) error {
	return s.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) error {
		b, err := q.DeleteBuild(ctx, store.DeleteBuildParams{OrgID: org, ID: id})
		if err != nil {
			return err
		}
		return s.deleteFiles(ctx, tx, b.StorageKey, b.IconKey)
	})
}

// DeleteApp removes an app with all its builds and links.
func (s *Service) DeleteApp(ctx context.Context, org, id uuid.UUID) error {
	return s.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) error {
		rows, err := q.DeleteAppBuilds(ctx, store.DeleteAppBuildsParams{OrgID: org, AppID: &id})
		if err != nil {
			return err
		}
		n, err := q.DeleteApp(ctx, store.DeleteAppParams{OrgID: org, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return pgx.ErrNoRows
		}
		var keys []string
		for _, r := range rows {
			keys = append(keys, r.StorageKey, r.IconKey)
		}
		return s.deleteFiles(ctx, tx, keys...)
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
	info, err := sandbox.Read(ctx, s.Reader, tmp.Name())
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
	err = s.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) error {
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
		if err := s.Notify.Announce(ctx, tx, b.OrgID, b.ID, nil); err != nil {
			return err
		}
		if len(info.DeviceIDs) == 0 {
			return nil
		}
		return q.AddBuildDevices(ctx, store.AddBuildDevicesParams{OrgID: b.OrgID, BuildID: b.ID, DeviceIds: info.DeviceIDs})
	})
	if store.IsNotFound(err) { // the build was deleted while it was being read
		if icon == "" {
			return nil
		}
		return s.Storage.Delete(ctx, icon)
	}
	return err
}
