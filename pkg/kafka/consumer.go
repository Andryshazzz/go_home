package kafka

import (
	"context"
	"fmt"
	"time"

	"go_home/pkg/logger"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.uber.org/zap"
)

type ConsumerConfig struct {
	Brokers []string
	Topic   string
	GroupID string
	Timeout time.Duration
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
	client  *kgo.Client
	timeout time.Duration
	log     *logger.Logger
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

	return &Consumer{client: client, timeout: cfg.Timeout, log: log}, nil
}

func (c *Consumer) Run(ctx context.Context, handle Handler) {
	for {
		fetches := c.client.PollFetches(ctx)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return
		}

		fetches.EachError(func(topic string, partition int32, err error) {
			c.log.Error("kafka fetch failed",
				zap.String("topic", topic),
				zap.Int32("partition", partition),
				zap.Error(err),
			)
		})

		processed := make([]*kgo.Record, 0)

		for _, record := range fetches.Records() {
			if ctx.Err() != nil {
				break
			}

			handle(ctx, Message{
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
