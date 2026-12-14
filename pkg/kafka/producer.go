package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

type ProducerConfig struct {
	Brokers []string
	Topic   string
	Timeout time.Duration
}

type Producer struct {
	client  *kgo.Client
	timeout time.Duration
}

func NewProducer(cfg ProducerConfig) (*Producer, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.DefaultProduceTopic(cfg.Topic),
		kgo.AllowAutoTopicCreation(),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka producer: %w", err)
	}

	return &Producer{client: client, timeout: cfg.Timeout}, nil
}

func (p *Producer) Publish(ctx context.Context, key string, value []byte) error {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	record := &kgo.Record{Key: []byte(key), Value: value}

	if err := p.client.ProduceSync(ctx, record).FirstErr(); err != nil {
		return fmt.Errorf("produce to kafka: %w", err)
	}

	return nil
}

func (p *Producer) Close() {
	p.client.Close()
}
