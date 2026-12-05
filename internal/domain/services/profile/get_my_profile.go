package profileservice

import (
	"context"
	"errors"
	"fmt"
	"go_home/internal/domain/entity"
	apperrors "go_home/pkg/errors"

	"github.com/google/uuid"
)

func (s *ProfileService) GetMyProfile(ctx context.Context, userID uuid.UUID) (entity.User, error) {
	cu, err := cachedLoad(ctx, s, userKey(userID), genKey(userID), func(ctx context.Context) (cachedUser, error) {
		user, err := s.loadUser(ctx, userID)
		if err != nil {
			return cachedUser{}, err
		}

		return toCachedUser(user), nil
	})
	if err != nil {
		return entity.User{}, err
	}

	return cu.toEntity(), nil
}

func (s *ProfileService) loadUser(ctx context.Context, userID uuid.UUID) (entity.User, error) {
	user, err := s.profileRepository.GetUserByID(ctx, userID)
	if err != nil {
		if errors.Is(err, apperrors.ErrNotFoundUser) {
			return entity.User{}, err
		}

		return entity.User{}, fmt.Errorf("%w: %w", apperrors.ErrInternal, err)
	}

	return user, nil
}
