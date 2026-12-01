package avatarcleanup

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"go_home/internal/domain/entity"
	"go_home/pkg/logger"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

const day = 24 * time.Hour

var (
	errStorageDown = errors.New("storage down")
	errDBFailure   = errors.New("db failure")
)

type fakeRepo struct {
	avatars   map[uuid.UUID]entity.Avatar
	listCalls int
	gotCutoff time.Time

	listErr   error
	deleteErr map[uuid.UUID]error
}

func (r *fakeRepo) ListExpired(_ context.Context, before time.Time, afterID uuid.UUID, limit int) ([]entity.Avatar, error) {
	r.listCalls++
	r.gotCutoff = before

	if r.listErr != nil {
		return nil, r.listErr
	}

	var out []entity.Avatar
	for _, a := range r.avatars {
		if a.DeletedAt != nil && a.DeletedAt.Before(before) && bytes.Compare(a.ID[:], afterID[:]) > 0 {
			out = append(out, a)
		}
	}

	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i].ID[:], out[j].ID[:]) < 0 })

	if len(out) > limit {
		out = out[:limit]
	}

	return out, nil
}

func (r *fakeRepo) DeleteRecord(_ context.Context, id uuid.UUID) error {
	if err := r.deleteErr[id]; err != nil {
		return err
	}
	if a, ok := r.avatars[id]; ok && a.DeletedAt != nil {
		delete(r.avatars, id)
	}

	return nil
}

type fakeStorage struct {
	objects     map[string]bool
	down        bool
	deleteCalls int
}

func (s *fakeStorage) Delete(_ context.Context, key string) error {
	s.deleteCalls++
	if s.down {
		return errStorageDown
	}

	delete(s.objects, key)

	return nil
}

type fixture struct {
	repo    *fakeRepo
	storage *fakeStorage
	worker  *Worker
}

func newFixture(batch int) *fixture {
	repo := &fakeRepo{avatars: map[uuid.UUID]entity.Avatar{}, deleteErr: map[uuid.UUID]error{}}
	storage := &fakeStorage{objects: map[string]bool{}}
	cfg := Config{Retention: 7 * day, BatchSize: batch}

	return &fixture{repo, storage, newWorker(repo, storage, cfg, &logger.Logger{Logger: zap.NewNop()})}
}

func (f *fixture) add(deletedAgo time.Duration, withFile bool) entity.Avatar {
	a := entity.Avatar{ID: uuid.New(), UserID: uuid.New(), ObjectKey: uuid.NewString() + ".jpg"}

	if deletedAgo > 0 {
		t := time.Now().Add(-deletedAgo)
		a.DeletedAt = &t
	}

	f.repo.avatars[a.ID] = a
	if withFile {
		f.storage.objects[a.ObjectKey] = true
	}

	return a
}

func (f *fixture) hasRecord(a entity.Avatar) bool { _, ok := f.repo.avatars[a.ID]; return ok }
func (f *fixture) hasFile(a entity.Avatar) bool   { return f.storage.objects[a.ObjectKey] }

func TestRun_OnlyTheExpiredAvatarDisappears(t *testing.T) {
	f := newFixture(100)
	active := f.add(0, true)
	yesterday := f.add(1*day, true)
	eightDaysAgo := f.add(8*day, true)

	res, err := f.worker.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if res != (Result{Found: 1, Purged: 1}) {
		t.Errorf("unexpected result: %+v", res)
	}
	if !f.hasRecord(active) || !f.hasFile(active) {
		t.Error("the active avatar must stay")
	}
	if !f.hasRecord(yesterday) || !f.hasFile(yesterday) {
		t.Error("an avatar deleted yesterday must stay")
	}
	if f.hasRecord(eightDaysAgo) || f.hasFile(eightDaysAgo) {
		t.Error("an avatar deleted eight days ago must disappear together with its file")
	}

	want := time.Now().Add(-7 * day)
	if diff := want.Sub(f.repo.gotCutoff); diff > 5*time.Second || diff < -5*time.Second {
		t.Errorf("the cutoff must be now minus 7 days, got %s", f.repo.gotCutoff)
	}
}

func TestRun_NothingToDo(t *testing.T) {
	f := newFixture(100)
	f.add(0, true)
	f.add(2*day, true)

	res, err := f.worker.Run(context.Background())
	if err != nil || res != (Result{}) {
		t.Fatalf("expected an empty result, got %+v, %v", res, err)
	}
	if f.storage.deleteCalls != 0 {
		t.Error("the storage must not be touched")
	}
}

func TestRun_StorageUnavailableKeepsTheRecords(t *testing.T) {
	f := newFixture(100)

	var expired []entity.Avatar
	for range 5 {
		expired = append(expired, f.add(9*day, true))
	}

	f.storage.down = true

	res, err := f.worker.Run(context.Background())
	if !errors.Is(err, errStorageDown) {
		t.Fatalf("expected the storage error, got %v", err)
	}
	if res.Purged != 0 || res.Failed != maxConsecutiveStorageFailures {
		t.Errorf("the run must stop after %d consecutive failures: %+v", maxConsecutiveStorageFailures, res)
	}
	for _, a := range expired {
		if !f.hasRecord(a) || !f.hasFile(a) {
			t.Fatal("while the storage is down both the record and the file must stay")
		}
	}

	f.storage.down = false

	if _, err := f.worker.Run(context.Background()); err != nil {
		t.Fatalf("the next run must finish the cleanup: %v", err)
	}
	for _, a := range expired {
		if f.hasRecord(a) || f.hasFile(a) {
			t.Fatal("after the storage is back everything must be removed")
		}
	}
}

func TestRun_AlreadyRemovedFileStillFinishesTheCleanup(t *testing.T) {
	f := newFixture(100)
	orphan := f.add(9*day, false)

	if _, err := f.worker.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if f.hasRecord(orphan) {
		t.Error("the record of an already removed file must be deleted")
	}
}

func TestRun_FailedRecordDeletionIsRetried(t *testing.T) {
	f := newFixture(100)
	a := f.add(9*day, true)
	f.repo.deleteErr[a.ID] = errDBFailure

	if _, err := f.worker.Run(context.Background()); err == nil {
		t.Fatal("a failed record deletion must fail the run so that the task is retried")
	}
	if f.hasFile(a) || !f.hasRecord(a) {
		t.Fatal("the file is gone and the record must stay for the retry")
	}

	delete(f.repo.deleteErr, a.ID)

	if _, err := f.worker.Run(context.Background()); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if f.hasRecord(a) {
		t.Error("the retry must remove the record")
	}
}

func TestRun_ProcessesAllBatches(t *testing.T) {
	f := newFixture(2)
	for range 5 {
		f.add(9*day, true)
	}

	res, err := f.worker.Run(context.Background())
	if err != nil || res.Purged != 5 {
		t.Fatalf("expected 5 purged, got %+v, %v", res, err)
	}
	if f.repo.listCalls != 3 {
		t.Errorf("5 avatars in batches of 2 are 3 queries, got %d", f.repo.listCalls)
	}
}

func TestRun_StuckAvatarDoesNotBlockTheRest(t *testing.T) {
	f := newFixture(2)
	stuck := f.add(9*day, true)
	f.repo.deleteErr[stuck.ID] = errDBFailure

	var others []entity.Avatar
	for range 3 {
		others = append(others, f.add(9*day, true))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := f.worker.Run(ctx)
	if err == nil || res.Failed != 1 || res.Purged != 3 {
		t.Fatalf("expected 3 purged and 1 failed, got %+v, %v", res, err)
	}
	for _, a := range others {
		if f.hasRecord(a) {
			t.Error("the other avatars must be removed")
		}
	}
}

func TestRun_ListFailure(t *testing.T) {
	f := newFixture(100)
	f.add(9*day, true)
	f.repo.listErr = errDBFailure

	if _, err := f.worker.Run(context.Background()); !errors.Is(err, errDBFailure) {
		t.Fatalf("expected the database error, got %v", err)
	}
	if f.storage.deleteCalls != 0 {
		t.Error("nothing may be removed when the list could not be read")
	}
}

func TestRun_CancelledContextStopsTheRun(t *testing.T) {
	f := newFixture(100)
	a := f.add(9*day, true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := f.worker.Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if !f.hasRecord(a) || !f.hasFile(a) {
		t.Error("an interrupted run must not remove anything")
	}
}

func TestConfigValidate(t *testing.T) {
	valid := Config{Schedule: "0 3 * * *", Timezone: "UTC", Retention: 7 * day, BatchSize: 100}
	if err := valid.Validate(); err != nil {
		t.Fatalf("the valid config was rejected: %v", err)
	}

	invalid := map[string]func(*Config){
		"empty schedule":          func(c *Config) { c.Schedule = "" },
		"not a cron expression":   func(c *Config) { c.Schedule = "every night" },
		"unknown time zone":       func(c *Config) { c.Timezone = "Mars/Base" },
		"zero retention":          func(c *Config) { c.Retention = 0 },
		"negative retention":      func(c *Config) { c.Retention = -day },
		"batch size is too small": func(c *Config) { c.BatchSize = 0 },
		"batch size is too big":   func(c *Config) { c.BatchSize = 5000 },
	}

	for name, mutate := range invalid {
		t.Run(name, func(t *testing.T) {
			cfg := valid
			mutate(&cfg)

			if err := cfg.Validate(); err == nil {
				t.Fatal("the invalid config was accepted")
			}
		})
	}
}
