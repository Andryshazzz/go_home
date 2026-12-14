package notification

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"go_home/internal/event"
	"go_home/pkg/kafka"
	"go_home/pkg/logger"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const (
	processedEventsTTL   = 10 * time.Minute
	processedEventsLimit = 10_000
)

type TransferEventHandler struct {
	hub       *Hub
	processed *processedEvents
	log       *logger.Logger
}

func NewTransferEventHandler(hub *Hub, log *logger.Logger) *TransferEventHandler {
	return &TransferEventHandler{
		hub:       hub,
		processed: newProcessedEvents(processedEventsTTL, processedEventsLimit),
		log:       log,
	}
}

func (h *TransferEventHandler) Handle(_ context.Context, msg kafka.Message) {
	var e event.TransferCompleted
	if err := json.Unmarshal(msg.Value, &e); err != nil {
		h.log.Warn("skip malformed transfer event",
			zap.Int32("partition", msg.Partition),
			zap.Int64("offset", msg.Offset),
			zap.Error(err),
		)

		return
	}

	if e.EventID == uuid.Nil || e.ToUserID == uuid.Nil {
		h.log.Warn("skip invalid transfer event",
			zap.Int32("partition", msg.Partition),
			zap.Int64("offset", msg.Offset),
		)

		return
	}

	log := h.log.With(zap.String("event_id", e.EventID.String()), zap.String("user_id", e.ToUserID.String()))

	if h.processed.markSeen(e.EventID) {
		log.Info("skip duplicate transfer event")

		return
	}

	text := fmt.Sprintf("You received %s", e.Amount.StringFixed(2))

	delivered, err := h.hub.sendNotification(e.ToUserID.String(), NewNotificationEvent(text))
	if err != nil {
		log.Error("send transfer notification failed", zap.Error(err))

		return
	}

	log.Info("transfer notification sent", zap.Int("delivered", delivered))
}
