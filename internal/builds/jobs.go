package builds

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/shipbeta/shipbeta/internal/notify"
	"github.com/shipbeta/shipbeta/internal/parser"
	"github.com/shipbeta/shipbeta/internal/store"
)

const (
	jobTimeout  = 10 * time.Minute
	maxAttempts = 3
	// Reading a build can use a few hundred MB, so only a couple run at once.
	maxWorkers = 2
)

type ProcessArgs struct {
	OrgID   uuid.UUID `json:"orgId"`
	BuildID uuid.UUID `json:"buildId"`
}

func (ProcessArgs) Kind() string { return "process_build" }
func (ProcessArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: maxAttempts}
}

type DeleteFilesArgs struct {
	Keys []string `json:"keys"`
}

func (DeleteFilesArgs) Kind() string { return "delete_files" }

type CleanupArgs struct{}

func (CleanupArgs) Kind() string { return "cleanup" }

func newJobs(s *Service) (*river.Client[pgx.Tx], error) {
	workers := river.NewWorkers()
	river.AddWorker(workers, river.WorkFunc(s.workProcess))
	river.AddWorker(workers, river.WorkFunc(s.workDeleteFiles))
	river.AddWorker(workers, river.WorkFunc(s.workCleanup))
	s.Notify.Register(workers)
	client, err := river.NewClient(riverpgxv5.New(s.Store.Pool()), &river.Config{
		Queues:     map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: maxWorkers}, notify.Queue: {MaxWorkers: 4}},
		Workers:    workers,
		Logger:     s.Log,
		JobTimeout: jobTimeout,
		// After a crash, pick interrupted jobs up again soon.
		RescueStuckJobsAfter: jobTimeout + time.Minute,
		PeriodicJobs: []*river.PeriodicJob{river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return CleanupArgs{}, nil },
			&river.PeriodicJobOpts{RunOnStart: true})},
	})
	if err == nil {
		s.Notify.Use(client)
	}
	return client, err
}

func (s *Service) Start(ctx context.Context) error {
	s.removeOldTempFiles()
	return s.jobs.Start(ctx)
}

// Close interrupts running jobs. They are retried on the next start.
func (s *Service) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := s.jobs.StopAndCancel(ctx); err != nil {
		s.Log.Error("stopping jobs", "err", err)
	}
}

func (s *Service) workProcess(ctx context.Context, job *river.Job[ProcessArgs]) error {
	b, err := s.Store.GetBuild(ctx, store.GetBuildParams{OrgID: job.Args.OrgID, ID: job.Args.BuildID})
	if store.IsNotFound(err) || err == nil && b.Status != "processing" {
		return nil // deleted or already done
	} else if err != nil {
		return err
	}
	if err = s.process(ctx, b); err == nil {
		return nil
	}
	msg := ""
	var pe *parser.Error
	switch {
	case errors.As(err, &pe): // the file itself is the problem, so retrying can't help
		msg = pe.Msg
	case job.Attempt >= job.MaxAttempts:
		msg = "Something went wrong while processing this build. Try uploading it again."
	default:
		return err
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Store.MarkBuildFailed(saveCtx, store.MarkBuildFailedParams{OrgID: b.OrgID, ID: b.ID, Error: msg}); err != nil {
		return err
	}
	if pe != nil {
		return nil
	}
	return err
}

func (s *Service) workDeleteFiles(ctx context.Context, job *river.Job[DeleteFilesArgs]) error {
	var errs []error
	for _, key := range job.Args.Keys {
		errs = append(errs, s.Storage.Delete(ctx, key))
	}
	return errors.Join(errs...)
}

func (s *Service) deleteFiles(ctx context.Context, tx pgx.Tx, keys ...string) error {
	keys = slices.DeleteFunc(keys, func(k string) bool { return k == "" })
	for batch := range slices.Chunk(keys, 200) {
		if _, err := s.jobs.InsertTx(ctx, tx, DeleteFilesArgs{Keys: batch}, nil); err != nil {
			return err
		}
	}
	return nil
}

// workCleanup removes what people leave behind: unfinished uploads, old failed
// builds and expired sessions.
func (s *Service) workCleanup(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	var errs []error
	uploads, err := s.Store.ExpiredUploads(ctx)
	errs = append(errs, err)
	for _, u := range uploads {
		err := s.Storage.AbortMultipart(ctx, u.StorageKey, u.StorageUploadID)
		if err == nil && u.Status == "completing" { // a crash may have left the finished file
			if _, gerr := s.Store.GetBuild(ctx, store.GetBuildParams{OrgID: u.OrgID, ID: u.ID}); store.IsNotFound(gerr) {
				err = s.Storage.Delete(ctx, u.StorageKey)
			}
		}
		if err == nil {
			err = s.Store.SetUploadStatus(ctx, store.SetUploadStatusParams{OrgID: u.OrgID, ID: u.ID, Status: "aborted"})
		}
		errs = append(errs, err)
	}
	errs = append(errs, s.Store.FailStuckBuilds(ctx), s.Store.DeleteOldUploads(ctx), s.Store.DeleteExpiredSessions(ctx), s.Store.DeleteExpiredInvites(ctx),
		s.Store.InTx(ctx, func(tx pgx.Tx, q *store.Queries) error {
			rows, err := q.DeleteOldFailedBuilds(ctx)
			if err != nil {
				return err
			}
			var keys []string
			for _, r := range rows {
				keys = append(keys, r.StorageKey, r.IconKey)
			}
			return s.deleteFiles(ctx, tx, keys...)
		}))
	return errors.Join(errs...)
}
