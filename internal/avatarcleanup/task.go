package avatarcleanup

import (
	"time"

	"github.com/hibiken/asynq"
)

const (
	TypeCleanup = "avatar:cleanup"
	Queue       = "maintenance"

	maxRetry      = 3
	taskTimeout   = 30 * time.Minute
	uniqueTTL     = 2 * time.Hour
	completedKeep = 24 * time.Hour
)

func NewCleanupTask() *asynq.Task {
	return asynq.NewTask(TypeCleanup, nil)
}

func enqueueOptions() []asynq.Option {
	return []asynq.Option{
		asynq.Queue(Queue),
		asynq.MaxRetry(maxRetry),
		asynq.Timeout(taskTimeout),
		asynq.Unique(uniqueTTL),
		asynq.Retention(completedKeep),
	}
}
