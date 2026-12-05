package avatarrepository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go_home/internal/domain/entity"
	"go_home/pkg/database"
	apperrors "go_home/pkg/errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type AvatarRepository struct {
	pool *database.ConnectionPool
}

func NewAvatarRepository(pool *database.ConnectionPool) *AvatarRepository {
	return &AvatarRepository{pool: pool}
}

func (r *AvatarRepository) CountActive(ctx context.Context, userID uuid.UUID) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	var count int
	if err := r.pool.QueryRow(ctx,
		`SELECT count(*) FROM avatars WHERE user_id = $1 AND deleted_at IS NULL;`,
		userID,
	).Scan(&count); err != nil {
		return 0, fmt.Errorf("count active avatars: %w", err)
	}

	return count, nil
}

func (r *AvatarRepository) CreateAvatar(
	ctx context.Context,
	avatar entity.Avatar,
	maxActive int,
) (entity.Avatar, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return entity.Avatar{}, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var locked int
	if err := tx.QueryRow(ctx,
		`SELECT 1 FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE;`,
		avatar.UserID,
	).Scan(&locked); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return entity.Avatar{}, apperrors.ErrNotFoundUser
		}

		return entity.Avatar{}, fmt.Errorf("lock user: %w", err)
	}

	var active int
	if err := tx.QueryRow(ctx,
		`SELECT count(*) FROM avatars WHERE user_id = $1 AND deleted_at IS NULL;`,
		avatar.UserID,
	).Scan(&active); err != nil {
		return entity.Avatar{}, fmt.Errorf("count active avatars: %w", err)
	}
	if active >= maxActive {
		return entity.Avatar{}, apperrors.ErrAvatarLimitReached
	}

	created := avatar
	if err := tx.QueryRow(ctx,
		`INSERT INTO avatars (id, user_id, object_key) VALUES ($1, $2, $3) RETURNING created_at;`,
		avatar.ID, avatar.UserID, avatar.ObjectKey,
	).Scan(&created.CreatedAt); err != nil {
		return entity.Avatar{}, fmt.Errorf("insert avatar: %w", err)
	}

	tag, err := tx.Exec(ctx, `DELETE FROM pending_objects WHERE object_key = $1;`, avatar.ObjectKey)
	if err != nil {
		return entity.Avatar{}, fmt.Errorf("release object key: %w", err)
	}
	if tag.RowsAffected() != 1 {
		return entity.Avatar{}, fmt.Errorf("object key %q is not reserved: the file may have been reclaimed", avatar.ObjectKey)
	}

	if err := tx.Commit(ctx); err != nil {
		return entity.Avatar{}, fmt.Errorf("commit tx: %w", err)
	}

	return created, nil
}

func (r *AvatarRepository) SoftDeleteAvatar(ctx context.Context, userID, avatarID uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	tag, err := r.pool.Exec(ctx,
		`UPDATE avatars SET deleted_at = now() WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL;`,
		avatarID, userID,
	)
	if err != nil {
		return fmt.Errorf("soft delete avatar: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return apperrors.ErrNotFoundAvatar
	}

	return nil
}

func (r *AvatarRepository) ListExpired(
	ctx context.Context,
	deletedBefore time.Time,
	afterID uuid.UUID,
	limit int,
) ([]entity.Avatar, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	rows, err := r.pool.Query(ctx, `
		SELECT id, user_id, object_key, created_at, deleted_at
		FROM avatars
		WHERE deleted_at IS NOT NULL
		  AND deleted_at < $1
		  AND id > $2
		ORDER BY id
		LIMIT $3;
	`, deletedBefore, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("list expired avatars: %w", err)
	}
	defer rows.Close()

	avatars := make([]entity.Avatar, 0, limit)
	for rows.Next() {
		var a entity.Avatar
		if err := rows.Scan(&a.ID, &a.UserID, &a.ObjectKey, &a.CreatedAt, &a.DeletedAt); err != nil {
			return nil, fmt.Errorf("scan expired avatar: %w", err)
		}

		avatars = append(avatars, a)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expired avatars: %w", err)
	}

	return avatars, nil
}

func (r *AvatarRepository) DeleteRecord(ctx context.Context, id uuid.UUID) error {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	if _, err := r.pool.Exec(ctx,
		`DELETE FROM avatars WHERE id = $1 AND deleted_at IS NOT NULL;`, id,
	); err != nil {
		return fmt.Errorf("delete avatar record: %w", err)
	}

	return nil
}

func (r *AvatarRepository) ReserveObjectKey(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	if _, err := r.pool.Exec(ctx, `INSERT INTO pending_objects (object_key) VALUES ($1);`, key); err != nil {
		return fmt.Errorf("reserve object key: %w", err)
	}

	return nil
}

func (r *AvatarRepository) ReleaseObjectKey(ctx context.Context, key string) error {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	if _, err := r.pool.Exec(ctx, `DELETE FROM pending_objects WHERE object_key = $1;`, key); err != nil {
		return fmt.Errorf("release object key: %w", err)
	}

	return nil
}

func (r *AvatarRepository) ListStaleReservations(
	ctx context.Context,
	olderThan time.Time,
	afterKey string,
	limit int,
) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.pool.OpTimeout())
	defer cancel()

	rows, err := r.pool.Query(ctx, `
		SELECT object_key
		FROM pending_objects
		WHERE created_at < $1 AND object_key > $2
		ORDER BY object_key
		LIMIT $3;
	`, olderThan, afterKey, limit)
	if err != nil {
		return nil, fmt.Errorf("list stale reservations: %w", err)
	}
	defer rows.Close()

	keys := make([]string, 0, limit)
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, fmt.Errorf("scan reservation: %w", err)
		}

		keys = append(keys, key)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate reservations: %w", err)
	}

	return keys, nil
}
