package avatarcleanup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go_home/internal/domain/entity"
	"go_home/pkg/logger"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"go.uber.org/zap"
)

const (
	maxConsecutiveStorageFailures = 3
	pendingGrace                  = time.Hour
)

type Repository interface {
	ListExpired(ctx context.Context, deletedBefore time.Time, afterID uuid.UUID, limit int) ([]entity.Avatar, error)
	DeleteRecord(ctx context.Context, id uuid.UUID) error
	ListStaleReservations(ctx context.Context, olderThan time.Time, afterKey string, limit int) ([]string, error)
	ReleaseObjectKey(ctx context.Context, key string) error
}

type FileStorage interface {
	Delete(ctx context.Context, key string) error
}

type Result struct {
	Found, Purged, Failed                      int
	OrphansFound, OrphansPurged, OrphansFailed int
}

type Worker struct {
	repo      Repository
	storage   FileStorage
	retention time.Duration
	batchSize int
	log       *logger.Logger
}

func newWorker(repo Repository, storage FileStorage, cfg Config, log *logger.Logger) *Worker {
	return &Worker{repo: repo, storage: storage, retention: cfg.Retention, batchSize: cfg.BatchSize, log: log}
}

func (w *Worker) ProcessTask(ctx context.Context, _ *asynq.Task) error {
	if id, ok := asynq.GetTaskID(ctx); ok {
		ctx = logger.WithRequestID(ctx, "cleanup-"+id)
	}

	_, err := w.Run(ctx)

	return err
}

func (w *Worker) logFor(ctx context.Context) *logger.Logger {
	if id := logger.RequestIDFromContext(ctx); id != "" {
		return w.log.With(zap.String("request_id", id))
	}

	return w.log
}

func (w *Worker) Run(ctx context.Context) (Result, error) {
	log := w.logFor(ctx)

	log.Info("avatar cleanup started",
		zap.Duration("retention", w.retention),
		zap.Duration("reservation_grace", pendingGrace),
	)

	res, avatarsErr := w.purgeAvatars(ctx, log, time.Now().Add(-w.retention))
	orphansErr := w.purgeStaleReservations(ctx, log, &res)

	log.Info("avatar cleanup finished",
		zap.Int("found", res.Found), zap.Int("purged", res.Purged), zap.Int("failed", res.Failed),
		zap.Int("orphans_found", res.OrphansFound), zap.Int("orphans_purged", res.OrphansPurged),
		zap.Int("orphans_failed", res.OrphansFailed),
	)

	return res, errors.Join(avatarsErr, orphansErr)
}

func (w *Worker) purgeAvatars(ctx context.Context, log *logger.Logger, cutoff time.Time) (Result, error) {
	var (
		res         Result
		afterID     uuid.UUID
		storageFail int
	)

	for {
		avatars, err := w.repo.ListExpired(ctx, cutoff, afterID, w.batchSize)
		if err != nil {
			log.Error("avatar cleanup failed: cannot list expired avatars", zap.Error(err))

			return res, fmt.Errorf("list expired avatars: %w", err)
		}

		for _, a := range avatars {
			if err := ctx.Err(); err != nil {
				log.Warn("avatar cleanup interrupted", zap.Error(err),
					zap.Int("purged", res.Purged), zap.Int("failed", res.Failed))

				return res, err
			}

			afterID = a.ID
			res.Found++

			if err := w.storage.Delete(ctx, a.ObjectKey); err != nil {
				res.Failed++
				storageFail++

				log.Warn("avatar file not removed, the record is kept for the next run",
					zap.String("avatar_id", a.ID.String()), zap.String("object_key", a.ObjectKey), zap.Error(err))

				if storageFail >= maxConsecutiveStorageFailures {
					log.Error("avatar cleanup aborted: the storage looks unavailable",
						zap.Int("purged", res.Purged), zap.Int("failed", res.Failed))

					return res, fmt.Errorf("storage unavailable: %w", err)
				}

				continue
			}

			storageFail = 0

			if err := w.repo.DeleteRecord(ctx, a.ID); err != nil {
				res.Failed++

				log.Warn("avatar record not removed, it will be retried next time",
					zap.String("avatar_id", a.ID.String()), zap.Error(err))

				continue
			}

			res.Purged++

			log.Debug("avatar purged",
				zap.String("avatar_id", a.ID.String()),
				zap.String("user_id", a.UserID.String()),
				zap.String("object_key", a.ObjectKey),
			)
		}

		if len(avatars) < w.batchSize {
			break
		}
	}

	if res.Failed > 0 {
		return res, fmt.Errorf("%d of %d expired avatars were not removed", res.Failed, res.Found)
	}

	return res, nil
}

func (w *Worker) purgeStaleReservations(ctx context.Context, log *logger.Logger, res *Result) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	var (
		cutoff         = time.Now().Add(-pendingGrace)
		afterKey       string
		storageFail    int
		lastStorageErr error
	)

	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		keys, err := w.repo.ListStaleReservations(ctx, cutoff, afterKey, w.batchSize)
		if err != nil {
			log.Error("avatar cleanup failed: cannot list stale reservations", zap.Error(err))

			return fmt.Errorf("list stale reservations: %w", err)
		}

		for _, key := range keys {
			if err := ctx.Err(); err != nil {
				return err
			}

			afterKey = key
			res.OrphansFound++

			if err := w.storage.Delete(ctx, key); err != nil {
				res.OrphansFailed++
				storageFail++
				lastStorageErr = err

				log.Warn("orphaned file not removed, the reservation is kept for the next run",
					zap.String("object_key", key), zap.Error(err))

				if storageFail >= maxConsecutiveStorageFailures {
					return fmt.Errorf("storage unavailable: %w", err)
				}

				continue
			}

			storageFail = 0

			if err := w.repo.ReleaseObjectKey(ctx, key); err != nil {
				res.OrphansFailed++

				log.Warn("reservation not released, it will be retried next time",
					zap.String("object_key", key), zap.Error(err))

				continue
			}

			res.OrphansPurged++

			log.Info("orphaned avatar file removed", zap.String("object_key", key))
		}

		if len(keys) < w.batchSize {
			break
		}
	}

	if res.OrphansFailed > 0 {
		return errors.Join(
			fmt.Errorf("%d of %d orphaned files were not removed", res.OrphansFailed, res.OrphansFound),
			lastStorageErr,
		)
	}

	return nil
}
