package transferservice

import (
	"context"
	"errors"
	"fmt"
	"go_home/internal/domain/entity"
	"go_home/internal/domain/validation"
	"go_home/internal/event"
	apperrors "go_home/pkg/errors"
	"go_home/pkg/logger"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

func (s *TransferService) Transfer(
	ctx context.Context,
	req entity.TransferRequest,
) (entity.TransferResult, error) {
	if req.FromUserID == req.ToUserID {
		return entity.TransferResult{}, apperrors.ErrInvalidArgument.WithDetails(
			apperrors.FieldError{Field: "to_user_id", Reason: "self"},
		)
	}
	if err := validation.AmountValue(req.Amount); err != nil {
		return entity.TransferResult{}, err
	}

	log := s.logFor(ctx).With(
		zap.String("from_user_id", req.FromUserID.String()),
		zap.String("to_user_id", req.ToUserID.String()),
		zap.String("amount", req.Amount.StringFixed(2)),
	)

	var result entity.TransferResult

	err := s.tx.WithinTx(ctx, func(ctx context.Context) error {
		locked, err := s.repository.LockUsers(ctx, req.FromUserID, req.ToUserID)
		if err != nil {
			return err
		}
		if locked != 2 {
			return apperrors.ErrNotFoundUser
		}

		balance, err := s.repository.Debit(ctx, req.FromUserID, req.Amount)
		if err != nil {
			return err
		}

		if err := s.repository.Credit(ctx, req.ToUserID, req.Amount); err != nil {
			return err
		}

		result = entity.TransferResult{Amount: req.Amount, Balance: balance}

		return nil
	})
	if err != nil {
		switch {
		case errors.Is(err, apperrors.ErrInsufficientFunds):
			log.Warn("transfer rejected", zap.String("reason", "insufficient_funds"))
			return entity.TransferResult{}, err
		case errors.Is(err, apperrors.ErrNotFoundUser):
			log.Warn("transfer rejected", zap.String("reason", "user_not_found"))
			return entity.TransferResult{}, err
		case errors.Is(err, apperrors.ErrInvalidArgument):
			log.Warn("transfer rejected", zap.String("reason", "invalid_argument"))
			return entity.TransferResult{}, err
		}

		return entity.TransferResult{}, fmt.Errorf("%w: transfer: %w", apperrors.ErrInternal, err)
	}

	log.Info("money transferred")

	s.publishCompleted(ctx, req, log)

	return result, nil
}

func (s *TransferService) publishCompleted(ctx context.Context, req entity.TransferRequest, log *logger.Logger) {
	e := event.TransferCompleted{
		EventID:    uuid.New(),
		FromUserID: req.FromUserID,
		ToUserID:   req.ToUserID,
		Amount:     req.Amount,
		CreatedAt:  time.Now().UTC(),
		RequestID:  logger.RequestIDFromContext(ctx),
	}

	if err := s.publisher.PublishTransferCompleted(context.WithoutCancel(ctx), e); err != nil {
		log.Error("publish transfer completed event failed",
			zap.String("event_id", e.EventID.String()),
			zap.Error(err),
		)

		return
	}

	log.Info("transfer completed event published", zap.String("event_id", e.EventID.String()))
}
