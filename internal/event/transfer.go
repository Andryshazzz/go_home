package event

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type TransferCompleted struct {
	EventID    uuid.UUID       `json:"event_id"`
	FromUserID uuid.UUID       `json:"from_user_id"`
	ToUserID   uuid.UUID       `json:"to_user_id"`
	Amount     decimal.Decimal `json:"amount"`
	CreatedAt  time.Time       `json:"created_at"`
	RequestID  string          `json:"request_id,omitempty"`
}
