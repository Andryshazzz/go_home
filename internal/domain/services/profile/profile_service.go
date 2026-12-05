package profileservice

import (
	"context"
	"go_home/internal/domain/entity"
	"sync"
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
	SetIfEquals(ctx context.Context, key string, value []byte, ttl time.Duration, guardKey string, guardValue int64) (bool, error)
	Bump(ctx context.Context, guardKey string, keys ...string) error
}

type ProfileService struct {
	profileRepository ProfileRepository
	avatarURLs        AvatarURLs
	cache             Cache
	ttl               time.Duration
	flight            singleflight.Group[string, []byte]
	flightCtx         context.Context
	flightCancel      context.CancelFunc
	flightMu          sync.Mutex
	flightCalls       map[string]*flightCall
	flightStopping    bool
	flightWG          sync.WaitGroup
}

type flightCall struct {
	ctx     context.Context
	cancel  context.CancelFunc
	waiters int
	done    bool
}

func NewProfileService(
	profileRepository ProfileRepository,
	avatarURLs AvatarURLs,
	cache Cache,
	ttl time.Duration,
) *ProfileService {
	flightCtx, flightCancel := context.WithCancel(context.Background())

	return &ProfileService{
		profileRepository: profileRepository,
		avatarURLs:        avatarURLs,
		cache:             cache,
		ttl:               ttl,
		flightCtx:         flightCtx,
		flightCancel:      flightCancel,
		flightCalls:       make(map[string]*flightCall),
	}
}

func (s *ProfileService) Shutdown(ctx context.Context) error {
	s.flightMu.Lock()
	s.flightStopping = true
	s.flightMu.Unlock()

	s.flightCancel()

	done := make(chan struct{})
	go func() {
		s.flightWG.Wait()
		close(done)
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return nil
	}
}

func (s *ProfileService) acquireFlight(key string) (*flightCall, bool) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()

	if s.flightStopping {
		return nil, false
	}

	call, ok := s.flightCalls[key]
	if !ok {
		callCtx, cancel := context.WithCancel(s.flightCtx)
		call = &flightCall{ctx: callCtx, cancel: cancel}
		s.flightCalls[key] = call
	}

	call.waiters++

	return call, true
}

func (s *ProfileService) releaseFlight(key string, call *flightCall) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()

	if call.waiters <= 0 {
		return
	}

	call.waiters--

	if call.waiters == 0 && !call.done {
		call.cancel()
	}

	if call.waiters == 0 && call.done {
		current, ok := s.flightCalls[key]
		if ok && current == call {
			delete(s.flightCalls, key)
		}
	}
}

func (s *ProfileService) beginFlightLoad(key string) (*flightCall, bool) {
	s.flightMu.Lock()
	defer s.flightMu.Unlock()

	call, ok := s.flightCalls[key]
	if !ok {
		return nil, false
	}

	s.flightWG.Add(1)

	return call, true
}

func (s *ProfileService) finishFlightLoad(key string, call *flightCall) {
	s.flightMu.Lock()
	call.done = true

	if call.waiters == 0 {
		current, ok := s.flightCalls[key]
		if ok && current == call {
			delete(s.flightCalls, key)
		}
	}
	s.flightMu.Unlock()

	s.flightWG.Done()
}
