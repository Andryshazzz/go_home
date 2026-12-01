package avatarcleanup

import (
	"context"
	"fmt"
	"time"

	"go_home/pkg/logger"

	"github.com/hibiken/asynq"
	"go.uber.org/zap"
)

type Deps struct {
	Redis   asynq.RedisConnOpt
	Repo    Repository
	Storage FileStorage
	Log     *logger.Logger
}

type Module struct {
	Queue *TaskQueue

	client    *asynq.Client
	server    *asynq.Server
	mux       *asynq.ServeMux
	scheduler *asynq.Scheduler
}

func New(cfg Config, deps Deps) (*Module, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("avatar cleanup config: %w", err)
	}

	loc, err := cfg.Location()
	if err != nil {
		return nil, err
	}

	log := deps.Log
	aLog := asynqLogger{log: log}

	worker := newWorker(deps.Repo, deps.Storage, cfg, log)

	server := asynq.NewServer(deps.Redis, asynq.Config{
		Concurrency:     1,
		Queues:          map[string]int{Queue: 1},
		ShutdownTimeout: 15 * time.Second,
		Logger:          aLog,
		LogLevel:        asynq.WarnLevel,
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, task *asynq.Task, err error) {
			id, _ := asynq.GetTaskID(ctx)
			retry, _ := asynq.GetRetryCount(ctx)
			maxRetries, _ := asynq.GetMaxRetry(ctx)

			log.Error("background task failed",
				zap.String("type", task.Type()), zap.String("task_id", id),
				zap.Int("retry", retry), zap.Int("max_retry", maxRetries), zap.Error(err))
		}),
	})

	mux := asynq.NewServeMux()
	mux.HandleFunc(TypeCleanup, worker.ProcessTask)

	scheduler := asynq.NewScheduler(deps.Redis, &asynq.SchedulerOpts{
		Location: loc,
		Logger:   aLog,
		LogLevel: asynq.WarnLevel,
	})
	if _, err := scheduler.Register(cfg.Schedule, NewCleanupTask(), enqueueOptions()...); err != nil {
		return nil, fmt.Errorf("register avatar cleanup schedule %q: %w", cfg.Schedule, err)
	}

	client := asynq.NewClient(deps.Redis)

	log.Info("avatar cleanup configured",
		zap.String("schedule", cfg.Schedule),
		zap.String("timezone", loc.String()),
		zap.Duration("retention", cfg.Retention),
		zap.Int("batch_size", cfg.BatchSize),
	)

	return &Module{
		Queue:     NewQueue(client),
		client:    client,
		server:    server,
		mux:       mux,
		scheduler: scheduler,
	}, nil
}

func (m *Module) Start() error {
	if err := m.server.Start(m.mux); err != nil {
		return fmt.Errorf("start asynq server: %w", err)
	}

	if err := m.scheduler.Start(); err != nil {
		m.server.Shutdown()

		return fmt.Errorf("start asynq scheduler: %w", err)
	}

	return nil
}

func (m *Module) Stop() {
	m.scheduler.Shutdown()
	m.server.Shutdown()
	_ = m.client.Close()
}

type asynqLogger struct{ log *logger.Logger }

func (l asynqLogger) Debug(args ...any) { l.log.Debug(fmt.Sprint(args...)) }
func (l asynqLogger) Info(args ...any)  { l.log.Info(fmt.Sprint(args...)) }
func (l asynqLogger) Warn(args ...any)  { l.log.Warn(fmt.Sprint(args...)) }
func (l asynqLogger) Error(args ...any) { l.log.Error(fmt.Sprint(args...)) }
func (l asynqLogger) Fatal(args ...any) { l.log.Fatal(fmt.Sprint(args...)) }
