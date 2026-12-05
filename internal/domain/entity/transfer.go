package entity

import "github.com/shopspring/decimal"

type TransferResult struct {
	Amount  decimal.Decimal
	Balance decimal.Decimal
}
