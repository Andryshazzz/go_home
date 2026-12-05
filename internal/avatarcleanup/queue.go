package avatarcleanup

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hibiken/asynq"
)

const enqueueTimeout = 5 * time.Second

type TaskQueue struct {
	client *asynq.Client
}

func NewQueue(client *asynq.Client) *TaskQueue {
	return &TaskQueue{client: client}
}

func (q *TaskQueue) EnqueueCleanup(ctx context.Context) (taskID string, alreadyQueued bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, enqueueTimeout)
	defer cancel()

	info, err := q.client.EnqueueContext(ctx, NewCleanupTask(), enqueueOptions()...)
	switch {
	case errors.Is(err, asynq.ErrDuplicateTask), errors.Is(err, asynq.ErrTaskIDConflict):
		return "", true, nil
	case err != nil:
		return "", false, fmt.Errorf("enqueue %s: %w", TypeCleanup, err)
	}

	return info.ID, false, nil
}
