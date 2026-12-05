package profileservice

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"go_home/internal/domain/entity"
	apperrors "go_home/pkg/errors"

	"github.com/google/uuid"
)

const testTTL = 30 * time.Second

var errRedisDown = errors.New("redis down")

type memCache struct {
	mu       sync.Mutex
	data     map[string][]byte
	ttls     map[string]time.Duration
	counters map[string]int64
	down     bool
	rejected int
}

func newMemCache() *memCache {
	return &memCache{
		data:     map[string][]byte{},
		ttls:     map[string]time.Duration{},
		counters: map[string]int64{},
	}
}

func (c *memCache) Get(_ context.Context, key string) ([]byte, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return nil, false, errRedisDown
	}
	v, ok := c.data[key]

	return v, ok, nil
}

func (c *memCache) Set(_ context.Context, key string, v []byte, ttl time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return errRedisDown
	}
	c.data[key], c.ttls[key] = v, ttl

	return nil
}

func (c *memCache) Delete(_ context.Context, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return errRedisDown
	}
	for _, k := range keys {
		delete(c.data, k)
	}

	return nil
}

func (c *memCache) Incr(_ context.Context, key string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return 0, errRedisDown
	}
	c.counters[key]++

	return c.counters[key], nil
}

func (c *memCache) GetInt(_ context.Context, key string) (int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return 0, errRedisDown
	}

	return c.counters[key], nil
}

func (c *memCache) SetIfEquals(
	_ context.Context, key string, v []byte, ttl time.Duration, guardKey string, guardValue int64,
) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return false, errRedisDown
	}
	if c.counters[guardKey] != guardValue {
		c.rejected++

		return false, nil
	}

	c.data[key], c.ttls[key] = v, ttl

	return true, nil
}

func (c *memCache) Bump(_ context.Context, guardKey string, keys ...string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.down {
		return errRedisDown
	}

	c.counters[guardKey]++

	for _, k := range keys {
		delete(c.data, k)
	}

	return nil
}

type cacheRepo struct {
	mu            sync.Mutex
	getCalls      int
	listCalls     int
	user          entity.User
	gate          chan struct{}
	afterRead     func()
	afterListRead func()
}

func (r *cacheRepo) calls() (get, list int) {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.getCalls, r.listCalls
}

func (r *cacheRepo) GetUserByID(context.Context, uuid.UUID) (entity.User, error) {
	r.mu.Lock()
	r.getCalls++
	u, gate, afterRead := r.user, r.gate, r.afterRead
	r.mu.Unlock()

	if afterRead != nil {
		afterRead()
	}

	if gate != nil {
		<-gate
	}

	return u, nil
}

func (r *cacheRepo) ListUsers(context.Context, entity.ListUsersRequest) ([]entity.User, int, error) {
	r.mu.Lock()
	r.listCalls++
	u, afterListRead := r.user, r.afterListRead
	r.mu.Unlock()

	if afterListRead != nil {
		afterListRead()
	}

	return []entity.User{u}, 1, nil
}

func (r *cacheRepo) UpdateUser(_ context.Context, req entity.UpdateProfileRequest) (entity.User, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if req.Login != nil {
		r.user.Login = *req.Login
	}

	return r.user, nil
}

func (r *cacheRepo) DeleteUser(context.Context, uuid.UUID) error { return nil }

func (r *cacheRepo) ListActiveUsers(context.Context, entity.ListActiveUsersRequest, int) ([]entity.ActiveUser, error) {
	return nil, nil
}

func (r *cacheRepo) setHooks(read, list func()) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.afterRead, r.afterListRead = read, list
}

func newCachedService(repo ProfileRepository, c *memCache) *ProfileService {
	return NewProfileService(repo, nil, c, testTTL)
}

func strPtr(s string) *string { return &s }

func TestCache_ProfileIsStoredWithTTL(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{
		ID: id, Login: "bobby", Email: "bob@example.com", Age: 30, Bio: "hi", PasswordHash: "secret-hash",
	}}
	c := newMemCache()
	s := newCachedService(repo, c)

	for range 3 {
		user, err := s.GetMyProfile(context.Background(), id)
		if err != nil || user.Login != "bobby" {
			t.Fatalf("read: %+v, %v", user, err)
		}
	}

	raw, ok := c.data[userKey(id)]
	if !ok {
		t.Fatal("the profile must be stored in the cache")
	}

	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("cache entry is not json: %v", err)
	}

	want := map[string]any{"id": id.String(), "login": "bobby", "email": "bob@example.com", "age": float64(30), "bio": "hi"}
	if !reflect.DeepEqual(stored, want) {
		t.Errorf("unexpected cache entry:\n got  %v\n want %v", stored, want)
	}

	if ttl := c.ttls[userKey(id)]; ttl != testTTL {
		t.Errorf("ttl must be %s, got %s", testTTL, ttl)
	}
	if get, _ := repo.calls(); get != 1 {
		t.Errorf("three reads must cost one database read, got %d", get)
	}
}

func TestCache_ListIsStoredWithTTL(t *testing.T) {
	repo := &cacheRepo{user: entity.User{ID: uuid.New(), Login: "bobby"}}
	c := newMemCache()
	s := newCachedService(repo, c)

	for range 2 {
		resp, err := s.ListUsers(context.Background(), entity.ListUsersRequest{Login: "bo"})
		if err != nil || len(resp.Users) != 1 || resp.Total != 1 {
			t.Fatalf("list: %+v, %v", resp, err)
		}
	}

	key := listKey(0, entity.ListUsersRequest{Login: "bo", Limit: defaultLimit})
	if _, ok := c.data[key]; !ok {
		t.Fatalf("the list must be stored under %q, got keys %v", key, c.data)
	}
	if ttl := c.ttls[key]; ttl != testTTL {
		t.Errorf("ttl must be %s, got %s", testTTL, ttl)
	}
	if _, list := repo.calls(); list != 1 {
		t.Errorf("two reads must cost one database read, got %d", list)
	}
}

func TestCache_UpdateRemovesTheEntries(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	s := newCachedService(repo, c)
	ctx := context.Background()

	_, _ = s.GetMyProfile(ctx, id)
	_, _ = s.ListUsers(ctx, entity.ListUsersRequest{})

	if c.counters[genKey(id)] != 0 {
		t.Errorf("the profile generation must not be bumped before update, got %d", c.counters[genKey(id)])
	}

	if _, ok := c.data[userKey(id)]; !ok {
		t.Fatal("the profile must be cached before the update")
	}

	if _, err := s.UpdateMyProfile(ctx, entity.UpdateProfileRequest{UserID: id, Login: strPtr("newlogin")}); err != nil {
		t.Fatalf("update: %v", err)
	}

	if _, ok := c.data[userKey(id)]; ok {
		t.Error("the profile entry must be removed after the update")
	}
	if c.counters[genKey(id)] != 1 {
		t.Errorf("the profile generation must be bumped by update, got %d", c.counters[genKey(id)])
	}
	if c.counters[listVersionKey] != 1 {
		t.Errorf("the list version must be bumped, got %d", c.counters[listVersionKey])
	}

	user, _ := s.GetMyProfile(ctx, id)
	if user.Login != "newlogin" {
		t.Errorf("a read right after the update must see the new login, got %q", user.Login)
	}

	list, _ := s.ListUsers(ctx, entity.ListUsersRequest{})
	if list.Users[0].Login != "newlogin" {
		t.Errorf("the list must be refreshed after the update, got %q", list.Users[0].Login)
	}
}

func TestCache_DeleteRemovesTheEntries(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	s := newCachedService(repo, c)
	ctx := context.Background()

	_, _ = s.GetMyProfile(ctx, id)

	if err := s.DeleteMyProfile(ctx, id); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, ok := c.data[userKey(id)]; ok {
		t.Error("the profile entry must be removed after the delete")
	}
	if c.counters[listVersionKey] != 1 {
		t.Error("the list version must be bumped after the delete")
	}
}

func TestCache_ConcurrentMissesLoadOnce(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}, gate: make(chan struct{})}
	s := newCachedService(repo, newMemCache())

	const n = 50

	var wg sync.WaitGroup
	wg.Add(n)

	for range n {
		go func() {
			defer wg.Done()

			if _, err := s.GetMyProfile(context.Background(), id); err != nil {
				t.Errorf("read: %v", err)
			}
		}()
	}

	time.Sleep(100 * time.Millisecond)
	close(repo.gate)
	wg.Wait()

	if get, _ := repo.calls(); get != 1 {
		t.Fatalf("%d concurrent misses must produce one database read, got %d", n, get)
	}
}

func TestCache_RedisDownFallsBackToDatabase(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	c.down = true
	s := newCachedService(repo, c)
	ctx := context.Background()

	if user, err := s.GetMyProfile(ctx, id); err != nil || user.Login != "bobby" {
		t.Fatalf("the profile must be served without redis: %+v, %v", user, err)
	}
	if _, err := s.ListUsers(ctx, entity.ListUsersRequest{}); err != nil {
		t.Fatalf("the list must be served without redis: %v", err)
	}
	if _, err := s.UpdateMyProfile(ctx, entity.UpdateProfileRequest{UserID: id, Login: strPtr("newlogin")}); err != nil {
		t.Fatalf("the update must not fail because the cache is down: %v", err)
	}
}

func TestCache_CorruptEntryIsReloaded(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	c.data[userKey(id)] = []byte("{not json")
	s := newCachedService(repo, c)

	user, err := s.GetMyProfile(context.Background(), id)
	if err != nil || user.Login != "bobby" {
		t.Fatalf("a corrupt entry must be treated as a miss: %+v, %v", user, err)
	}
	if string(c.data[userKey(id)]) == "{not json" {
		t.Error("the corrupt entry must be overwritten")
	}
}

func TestCache_InvalidListRequestIsNotCached(t *testing.T) {
	c := newMemCache()
	s := newCachedService(&cacheRepo{}, c)

	_, err := s.ListUsers(context.Background(), entity.ListUsersRequest{Limit: maxLimit + 1})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument, got %v", err)
	}
	if len(c.data) != 0 {
		t.Errorf("an invalid request must not create cache entries: %v", c.data)
	}
}

// Сценарий ревьюера: GET прочитал старый профиль, PATCH записал новый и сбросил кэш, и только после этого
// GET записывает прочитанное в кэш. Без защиты старый логин жил бы в кэше до конца TTL.
func TestCache_LateReaderCannotBringBackTheOldProfile(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	s := newCachedService(repo, c)
	ctx := context.Background()

	loaded, proceed := make(chan struct{}), make(chan struct{})
	repo.setHooks(func() { close(loaded); <-proceed }, nil)

	readerDone := make(chan struct{})

	go func() {
		defer close(readerDone)

		if _, err := s.GetMyProfile(ctx, id); err != nil {
			t.Errorf("the slow reader: %v", err)
		}
	}()

	<-loaded // читатель получил СТАРЫЙ профиль и остановился перед записью в кэш
	repo.setHooks(nil, nil)

	if _, err := s.UpdateMyProfile(ctx, entity.UpdateProfileRequest{UserID: id, Login: strPtr("newlogin")}); err != nil {
		t.Fatalf("update: %v", err)
	}

	close(proceed) // теперь читатель пытается записать то, что прочитал до обновления
	<-readerDone

	if c.rejected != 1 {
		t.Errorf("the stale write must be rejected by the generation guard, rejected=%d", c.rejected)
	}

	if raw, ok := c.data[userKey(id)]; ok && strings.Contains(string(raw), "bobby") {
		t.Fatalf("the old profile was written to the cache: %s", raw)
	}

	user, err := s.GetMyProfile(ctx, id)
	if err != nil || user.Login != "newlogin" {
		t.Fatalf("every following read must see the new login, got %q, %v", user.Login, err)
	}
}

// Загрузка, начатая после обновления, записывает свежие данные: защита не мешает кэшу работать.
func TestCache_FillAfterTheUpdateIsAccepted(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	s := newCachedService(repo, c)
	ctx := context.Background()

	if _, err := s.UpdateMyProfile(ctx, entity.UpdateProfileRequest{UserID: id, Login: strPtr("newlogin")}); err != nil {
		t.Fatalf("update: %v", err)
	}

	_, _ = s.GetMyProfile(ctx, id)
	_, _ = s.GetMyProfile(ctx, id)

	if c.rejected != 0 {
		t.Errorf("nothing was invalidated during the load, rejected=%d", c.rejected)
	}
	if get, _ := repo.calls(); get != 1 {
		t.Errorf("the second read must come from the cache, got %d database reads", get)
	}
}

// У списка то же окно, но оно безвредно: опоздавшая запись уходит под старую версию, которую уже не читают.
func TestCache_LateListReaderCannotServeAStaleList(t *testing.T) {
	id := uuid.New()
	repo := &cacheRepo{user: entity.User{ID: id, Login: "bobby"}}
	c := newMemCache()
	s := newCachedService(repo, c)
	ctx := context.Background()

	loaded, proceed := make(chan struct{}), make(chan struct{})
	repo.setHooks(nil, func() { close(loaded); <-proceed })

	readerDone := make(chan struct{})

	go func() {
		defer close(readerDone)

		if _, err := s.ListUsers(ctx, entity.ListUsersRequest{}); err != nil {
			t.Errorf("the slow reader: %v", err)
		}
	}()

	<-loaded
	repo.setHooks(nil, nil)

	if _, err := s.UpdateMyProfile(ctx, entity.UpdateProfileRequest{UserID: id, Login: strPtr("newlogin")}); err != nil {
		t.Fatalf("update: %v", err)
	}

	close(proceed)
	<-readerDone

	list, err := s.ListUsers(ctx, entity.ListUsersRequest{})
	if err != nil || list.Users[0].Login != "newlogin" {
		t.Fatalf("the list must show the new login, got %+v, %v", list, err)
	}
}

type cancellableRepo struct {
	user    entity.User
	started chan struct{}
	done    chan struct{}
}

func newCancellableRepo() *cancellableRepo {
	return &cancellableRepo{
		user:    entity.User{ID: uuid.New(), Login: "bobby"},
		started: make(chan struct{}),
		done:    make(chan struct{}),
	}
}

func (r *cancellableRepo) GetUserByID(ctx context.Context, _ uuid.UUID) (entity.User, error) {
	close(r.started)
	defer close(r.done)

	<-ctx.Done()

	return entity.User{}, ctx.Err()
}

func (r *cancellableRepo) ListUsers(context.Context, entity.ListUsersRequest) ([]entity.User, int, error) {
	return []entity.User{r.user}, 1, nil
}

func (r *cancellableRepo) UpdateUser(_ context.Context, _ entity.UpdateProfileRequest) (entity.User, error) {
	return r.user, nil
}

func (r *cancellableRepo) DeleteUser(context.Context, uuid.UUID) error { return nil }

func (r *cancellableRepo) ListActiveUsers(context.Context, entity.ListActiveUsersRequest, int) ([]entity.ActiveUser, error) {
	return nil, nil
}

func TestCache_CanceledRequestCancelsDatabaseLoad(t *testing.T) {
	repo := newCancellableRepo()
	s := newCachedService(repo, newMemCache())

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)

	go func() {
		_, err := s.GetMyProfile(ctx, repo.user.ID)
		errCh <- err
	}()

	<-repo.started
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("GetMyProfile did not finish after request cancel")
	}

	select {
	case <-repo.done:
	case <-time.After(time.Second):
		t.Fatal("repository load did not stop after request cancel")
	}
}

func TestCache_ShutdownWaitsForSingleflightLoad(t *testing.T) {
	repo := newCancellableRepo()
	s := newCachedService(repo, newMemCache())

	errCh := make(chan error, 1)

	go func() {
		_, err := s.GetMyProfile(context.Background(), repo.user.ID)
		errCh <- err
	}()

	<-repo.started

	shutdownCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := s.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	select {
	case <-repo.done:
	case <-time.After(time.Second):
		t.Fatal("shutdown returned before load finished")
	}

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled after shutdown, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("GetMyProfile did not return after shutdown")
	}
}
