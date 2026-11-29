package profileservice

import (
	"context"
	"go_home/internal/domain/entity"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7/pkg/singleflight"
)

type ProfileRepository interface {
	GetUserByID(ctx context.Context, id uuid.UUID) (entity.User, error)
	ListUsers(ctx context.Context, filter entity.ListUsersRequest) ([]entity.User, int, error)
	UpdateUser(ctx context.Context, req entity.UpdateProfileRequest) (entity.User, error)
	DeleteUser(ctx context.Context, id uuid.UUID) error
	ListActiveUsers(ctx context.Context, req entity.ListActiveUsersRequest, minAvatars int) ([]entity.ActiveUser, error)
}

type AvatarURLs interface {
	PresignedGetURL(ctx context.Context, key string, ttl time.Duration) (string, error)
}

type Cache interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, value []byte, ttl time.Duration) error
	Delete(ctx context.Context, keys ...string) error
	Incr(ctx context.Context, key string) (int64, error)
	GetInt(ctx context.Context, key string) (int64, error)
}

type ProfileService struct {
	profileRepository ProfileRepository
	avatarURLs        AvatarURLs
	cache             Cache
	ttl               time.Duration
	flight            singleflight.Group[string, []byte]
}

func NewProfileService(
	profileRepository ProfileRepository,
	avatarURLs AvatarURLs,
	cache Cache,
	ttl time.Duration,
) *ProfileService {
	return &ProfileService{
		profileRepository: profileRepository,
		avatarURLs:        avatarURLs,
		cache:             cache,
		ttl:               ttl,
	}
}
