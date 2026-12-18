package transferservice

import (
	"context"
	"go_home/internal/event"
	"go_home/pkg/logger"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

type Transactor interface {
	WithinTx(ctx context.Context, fn func(ctx context.Context) error) error
}

type TransferRepository interface {
	LockUsers(ctx context.Context, firstID, secondID uuid.UUID) (int, error)
	Debit(ctx context.Context, userID uuid.UUID, amount decimal.Decimal) (decimal.Decimal, error)
	Credit(ctx context.Context, userID uuid.UUID, amount decimal.Decimal) error
}

type TransferEventPublisher interface {
	PublishTransferCompleted(ctx context.Context, e event.TransferCompleted) error
}

type TransferService struct {
	tx         Transactor
	repository TransferRepository
	publisher  TransferEventPublisher
	log        *logger.Logger
}

func NewTransferService(
	tx Transactor,
	repository TransferRepository,
	publisher TransferEventPublisher,
	log *logger.Logger,
) *TransferService {
	return &TransferService{tx: tx, repository: repository, publisher: publisher, log: log}
}

func (s *TransferService) logFor(ctx context.Context) *logger.Logger {
	if id := logger.RequestIDFromContext(ctx); id != "" {
		return s.log.With(zap.String("request_id", id))
	}

	return s.log
}
