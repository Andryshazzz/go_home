package kafka

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go_home/pkg/logger"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/zap"
)

type ConsumerConfig struct {
	Brokers         []string
	Topic           string
	GroupID         string
	Timeout         time.Duration
	ShutdownTimeout time.Duration
}

type Message struct {
	Topic     string
	Partition int32
	Offset    int64
	Key       []byte
	Value     []byte
}

type Handler func(ctx context.Context, msg Message)

type Consumer struct {
	client          *kgo.Client
	timeout         time.Duration
	shutdownTimeout time.Duration
	log             *logger.Logger
}

func NewConsumer(cfg ConsumerConfig, log *logger.Logger) (*Consumer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.ConsumerGroup(cfg.GroupID),
		kgo.ConsumeTopics(cfg.Topic),
		kgo.DisableAutoCommit(),
		kgo.AllowAutoTopicCreation(),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}

	return &Consumer{
		client:          client,
		timeout:         cfg.Timeout,
		shutdownTimeout: cfg.ShutdownTimeout,
		log:             log,
	}, nil
}

func (c *Consumer) Run(ctx context.Context, handle Handler) {
	for {
		fetches := c.client.PollFetches(ctx)
		if fetches.IsClientClosed() {
			return
		}

		fetches.EachError(func(topic string, partition int32, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}

			c.log.Error("kafka fetch failed",
				zap.String("topic", topic),
				zap.Int32("partition", partition),
				zap.Error(err),
			)
		})

		c.processBatch(ctx, fetches.Records(), handle)

		if ctx.Err() != nil {
			return
		}
	}
}

func (c *Consumer) processBatch(ctx context.Context, records []*kgo.Record, handle Handler) {
	if len(records) == 0 {
		return
	}

	batchCtx, release := c.batchContext(ctx)
	defer release()

	processed := make([]*kgo.Record, 0, len(records))

	for _, record := range records {
		if batchCtx.Err() != nil {
			c.log.Warn("kafka batch interrupted by shutdown timeout",
				zap.Int("processed", len(processed)),
				zap.Int("total", len(records)),
			)

			break
		}

		handle(batchCtx, Message{
			Topic:     record.Topic,
			Partition: record.Partition,
			Offset:    record.Offset,
			Key:       record.Key,
			Value:     record.Value,
		})

		processed = append(processed, record)
	}

	c.commit(ctx, processed)
}

func (c *Consumer) batchContext(ctx context.Context) (context.Context, func()) {
	batchCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))

	stop := context.AfterFunc(ctx, func() {
		timer := time.NewTimer(c.shutdownTimeout)
		defer timer.Stop()

		select {
		case <-timer.C:
			cancel()
		case <-batchCtx.Done():
		}
	})

	return batchCtx, func() {
		stop()
		cancel()
	}
}

func (c *Consumer) Close() {
	c.client.Close()
}

func (c *Consumer) commit(ctx context.Context, records []*kgo.Record) {
	if len(records) == 0 {
		return
	}

	commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.timeout)
	defer cancel()

	if err := c.client.CommitRecords(commitCtx, records...); err != nil {
		c.log.Error("kafka commit offsets failed", zap.Int("records", len(records)), zap.Error(err))
	}
}
