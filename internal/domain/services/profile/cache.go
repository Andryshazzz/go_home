package profileservice

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"go_home/internal/domain/entity"
	apperrors "go_home/pkg/errors"

	"github.com/google/uuid"
)

const (
	keyPrefix      = "profile:v1:"
	listVersionKey = keyPrefix + "list:version"
)

type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
	Incr(ctx context.Context, key string) (int64, error)
	GetInt(ctx context.Context, key string) (int64, error)
}

type cachedUser struct {
	ID    uuid.UUID `json:"id"`
	Login string    `json:"login"`
	Email string    `json:"email"`
	Age   int       `json:"age"`
	Bio   string    `json:"bio"`
}

type cachedList struct {
	Users []cachedUser `json:"users"`
	Total int          `json:"total"`
}

func toCachedUser(u entity.User) cachedUser {
	return cachedUser{ID: u.ID, Login: u.Login, Email: u.Email, Age: u.Age, Bio: u.Bio}
}

func (c cachedUser) toEntity() entity.User {
	return entity.User{ID: c.ID, Login: c.Login, Email: c.Email, Age: c.Age, Bio: c.Bio}
}

func toCachedList(r *entity.ListUsersResponse) cachedList {
	users := make([]cachedUser, 0, len(r.Users))
	for _, u := range r.Users {
		users = append(users, toCachedUser(u))
	}

	return cachedList{Users: users, Total: r.Total}
}

func (l cachedList) toEntity() *entity.ListUsersResponse {
	users := make([]entity.User, 0, len(l.Users))
	for _, u := range l.Users {
		users = append(users, u.toEntity())
	}

	return &entity.ListUsersResponse{Users: users, Total: l.Total}
}

func userKey(id uuid.UUID) string { return keyPrefix + "user:" + id.String() }

func listKey(version int64, req entity.ListUsersRequest) string {
	return fmt.Sprintf("%slist:%d:limit=%d:offset=%d:login=%s", keyPrefix, version, req.Limit, req.Offset, req.Login)
}

func (s *ProfileService) invalidate(ctx context.Context, userID uuid.UUID) {
	ctx = context.WithoutCancel(ctx)

	key := userKey(userID)
	s.flight.Forget(key)

	_ = s.cache.Delete(ctx, key)
	_, _ = s.cache.Incr(ctx, listVersionKey)
}

func cachedLoad[T any](
	ctx context.Context,
	s *ProfileService,
	key string,
	load func(ctx context.Context) (T, error),
) (T, error) {
	var zero T

	data, hit, err := s.cache.Get(ctx, key)
	cacheUp := err == nil

	if cacheUp && hit {
		var v T
		if json.Unmarshal(data, &v) == nil {
			return v, nil
		}
	}

	ch := s.flight.DoChan(key, func() ([]byte, error) {
		loadCtx := context.WithoutCancel(ctx)

		if cacheUp {
			if cached, ok, err := s.cache.Get(loadCtx, key); err == nil && ok && decodes[T](cached) {
				return cached, nil
			}
		}

		v, err := load(loadCtx)
		if err != nil {
			return nil, err
		}

		encoded, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("%w: encode cache entry: %w", apperrors.ErrInternal, err)
		}

		if cacheUp {
			_ = s.cache.Set(loadCtx, key, encoded, s.ttl)
		}

		return encoded, nil
	})

	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case res := <-ch:
		if res.Err != nil {
			return zero, res.Err
		}

		var v T
		if err := json.Unmarshal(res.Val, &v); err != nil {
			return zero, fmt.Errorf("%w: decode cache entry: %w", apperrors.ErrInternal, err)
		}

		return v, nil
	}
}

func decodes[T any](data []byte) bool {
	var v T

	return json.Unmarshal(data, &v) == nil
}
