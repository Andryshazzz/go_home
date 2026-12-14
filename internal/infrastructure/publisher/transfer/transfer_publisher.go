package transferpublisher

import (
	"context"
	"encoding/json"
	"fmt"

	"go_home/internal/event"
)

type Producer interface {
	Publish(ctx context.Context, key string, value []byte) error
}

type TransferPublisher struct {
	producer Producer
}

func NewTransferPublisher(producer Producer) *TransferPublisher {
	return &TransferPublisher{producer: producer}
}

func (p *TransferPublisher) PublishTransferCompleted(ctx context.Context, e event.TransferCompleted) error {
	payload, err := json.Marshal(e)
	if err != nil {
		return fmt.Errorf("marshal transfer completed event: %w", err)
	}

	return p.producer.Publish(ctx, e.ToUserID.String(), payload)
}
