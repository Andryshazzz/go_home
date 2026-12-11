package transferrepository

import (
	"context"
	"errors"
	"fmt"

	"go_home/pkg/database"
	apperrors "go_home/pkg/errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shopspring/decimal"
)

const (
	pgNumericOutOfRange = "22003"
	pgCheckViolation    = "23514"
)

type TransferRepository struct {
	pool *database.ConnectionPool
}

func NewTransferRepository(pool *database.ConnectionPool) *TransferRepository {
	return &TransferRepository{pool: pool}
}

func (r *TransferRepository) LockUsers(ctx context.Context, firstID, secondID uuid.UUID) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	rows, err := r.pool.Executor(ctx).Query(ctx, `
		SELECT id
		FROM users
		WHERE id IN ($1, $2) AND deleted_at IS NULL
		ORDER BY id
		FOR NO KEY UPDATE;
	`, firstID, secondID)
	if err != nil {
		return 0, fmt.Errorf("lock users: %w", err)
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		count++
	}

	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("lock users: %w", err)
	}

	return count, nil
}

func (r *TransferRepository) Debit(
	ctx context.Context,
	userID uuid.UUID,
	amount decimal.Decimal,
) (decimal.Decimal, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	var balance decimal.Decimal

	err := r.pool.Executor(ctx).QueryRow(ctx, `
		UPDATE users
		SET balance = balance - $2
		WHERE id = $1 AND balance >= $2 AND deleted_at IS NULL
		RETURNING balance;
	`, userID, amount.String()).Scan(&balance)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) || isPgError(err, pgCheckViolation) {
			return decimal.Zero, apperrors.ErrInsufficientFunds
		}

		return decimal.Zero, fmt.Errorf("debit balance: %w", err)
	}

	return balance, nil
}

func (r *TransferRepository) Credit(ctx context.Context, userID uuid.UUID, amount decimal.Decimal) error {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	tag, err := r.pool.Executor(ctx).Exec(ctx, `
		UPDATE users
		SET balance = balance + $2
		WHERE id = $1 AND deleted_at IS NULL;
	`, userID, amount.String())
	if err != nil {
		if isPgError(err, pgNumericOutOfRange) {
			return apperrors.ErrInvalidArgument.WithDetails(
				apperrors.FieldError{Field: "amount", Reason: "overflow"},
			)
		}

		return fmt.Errorf("credit balance: %w", err)
	}

	if tag.RowsAffected() == 0 {
		return apperrors.ErrNotFoundUser
	}

	return nil
}

func isPgError(err error, code string) bool {
	var pgErr *pgconn.PgError

	return errors.As(err, &pgErr) && pgErr.Code == code
}
