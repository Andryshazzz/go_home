package notification

import (
	"time"

	"github.com/shopspring/decimal"
)

type EventType string

const (
	EventBalanceChanged EventType = "balance.changed"
)

type BalanceChanged struct {
	Balance decimal.Decimal `json:"balance"`
	Delta   decimal.Decimal `json:"delta"`
}

type Event struct {
	Type      EventType      `json:"type"`
	Data      BalanceChanged `json:"data"`
	CreatedAt time.Time      `json:"created_at"`
}

func NewBalanceChangedEvent(balance, delta decimal.Decimal) Event {
	return Event{
		Type:      EventBalanceChanged,
		Data:      BalanceChanged{Balance: balance, Delta: delta},
		CreatedAt: time.Now().UTC(),
	}
}
