package avatarcleanup

import (
	"context"
	"fmt"
	"time"

	"go_home/internal/domain/entity"
	"go_home/pkg/logger"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"go.uber.org/zap"
)

const maxConsecutiveStorageFailures = 3

func logFor(ctx context.Context, base *logger.Logger) *logger.Logger {
	if id := logger.RequestIDFromContext(ctx); id != "" {
		return base.With(zap.String("request_id", id))
	}

	return base
}

func taskContext(ctx context.Context) context.Context {
	if id, ok := asynq.GetTaskID(ctx); ok {
		return logger.WithRequestID(ctx, "cleanup-"+id)
	}

	return ctx
}

type Repository interface {
	ListExpired(ctx context.Context, deletedBefore time.Time, afterID uuid.UUID, limit int) ([]entity.Avatar, error)
	DeleteRecord(ctx context.Context, id uuid.UUID) error
}

type FileStorage interface {
	Delete(ctx context.Context, key string) error
}

type Result struct {
	Found, Purged, Failed int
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
	ctx = taskContext(ctx)

	_, err := w.Run(ctx)

	return err
}

func (w *Worker) Run(ctx context.Context) (Result, error) {
	log := logFor(ctx, w.log)
	cutoff := time.Now().Add(-w.retention)

	log.Info("avatar cleanup started",
		zap.Time("deleted_before", cutoff),
		zap.Duration("retention", w.retention),
	)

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

	log.Info("avatar cleanup finished",
		zap.Int("found", res.Found), zap.Int("purged", res.Purged), zap.Int("failed", res.Failed))

	if res.Failed > 0 {
		return res, fmt.Errorf("%d of %d expired avatars were not removed", res.Failed, res.Found)
	}

	return res, nil
}
