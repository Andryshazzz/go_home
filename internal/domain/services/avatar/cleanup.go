package avatarservice

import (
	"context"
	"fmt"

	"go_home/internal/domain/entity"
	apperrors "go_home/pkg/errors"
	"go_home/pkg/logger"

	"go.uber.org/zap"
)

type TaskQueue interface {
	EnqueueCleanup(ctx context.Context) (taskID string, alreadyQueued bool, err error)
}

type CleanupService struct {
	queue TaskQueue
	log   *logger.Logger
}

func NewCleanupService(queue TaskQueue, log *logger.Logger) *CleanupService {
	return &CleanupService{queue: queue, log: log}
}

func (s *CleanupService) logFor(ctx context.Context) *logger.Logger {
	if id := logger.RequestIDFromContext(ctx); id != "" {
		return s.log.With(zap.String("request_id", id))
	}

	return s.log
}

func (s *CleanupService) EnqueueCleanup(ctx context.Context) (entity.CleanupTask, error) {
	taskID, alreadyQueued, err := s.queue.EnqueueCleanup(ctx)
	if err != nil {
		return entity.CleanupTask{}, fmt.Errorf("%w: %w", apperrors.ErrInternal, err)
	}

	log := s.logFor(ctx)

	if alreadyQueued {
		log.Info("avatar cleanup is already queued", zap.String("source", "manual"))

		return entity.CleanupTask{AlreadyQueued: true}, nil
	}

	log.Info("avatar cleanup enqueued", zap.String("source", "manual"), zap.String("task_id", taskID))

	return entity.CleanupTask{ID: taskID}, nil
}
