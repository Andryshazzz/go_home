package dto

import "github.com/shopspring/decimal"

type NotifyRequest struct {
	UserID  string          `json:"user_id" binding:"required"`
	Balance decimal.Decimal `json:"balance"`
	Delta   decimal.Decimal `json:"delta"`
}
