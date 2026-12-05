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
	"github.com/hibiken/asynq"
	"go.uber.org/zap"
)

const day = 24 * time.Hour

var (
	errStorageDown = errors.New("storage down")
	errDBFailure   = errors.New("db failure")
)

type fakeRepo struct {
	avatars      map[uuid.UUID]entity.Avatar
	reservations map[string]time.Time

	avatarListCalls      int
	reservationListCalls int
	gotCutoff            time.Time

	listErr    error
	deleteErr  map[uuid.UUID]error
	releaseErr map[string]error
}

func (r *fakeRepo) ListExpired(
	_ context.Context,
	before time.Time,
	afterID uuid.UUID,
	limit int,
) ([]entity.Avatar, error) {
	r.avatarListCalls++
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

func (r *fakeRepo) ListStaleReservations(
	_ context.Context,
	olderThan time.Time,
	afterKey string,
	limit int,
) ([]string, error) {
	r.reservationListCalls++

	var keys []string
	for key, at := range r.reservations {
		if at.Before(olderThan) && key > afterKey {
			keys = append(keys, key)
		}
	}

	sort.Strings(keys)

	if len(keys) > limit {
		keys = keys[:limit]
	}

	return keys, nil
}

func (r *fakeRepo) ReleaseObjectKey(_ context.Context, key string) error {
	if err := r.releaseErr[key]; err != nil {
		return err
	}

	delete(r.reservations, key)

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
	repo := &fakeRepo{
		avatars:      map[uuid.UUID]entity.Avatar{},
		reservations: map[string]time.Time{},
		deleteErr:    map[uuid.UUID]error{},
		releaseErr:   map[string]error{},
	}
	storage := &fakeStorage{objects: map[string]bool{}}
	cfg := Config{Retention: 7 * day, BatchSize: batch}

	return &fixture{
		repo:    repo,
		storage: storage,
		worker:  newWorker(repo, storage, cfg, &logger.Logger{Logger: zap.NewNop()}),
	}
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

func (f *fixture) reserve(age time.Duration, withFile bool) string {
	key := uuid.NewString() + ".jpg"
	f.repo.reservations[key] = time.Now().Add(-age)

	if withFile {
		f.storage.objects[key] = true
	}

	return key
}

func (f *fixture) hasRecord(a entity.Avatar) bool { _, ok := f.repo.avatars[a.ID]; return ok }
func (f *fixture) hasFile(a entity.Avatar) bool   { return f.storage.objects[a.ObjectKey] }
func (f *fixture) hasReservation(key string) bool { _, ok := f.repo.reservations[key]; return ok }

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
	if f.repo.avatarListCalls != 3 {
		t.Errorf("5 avatars in batches of 2 are 3 queries, got %d", f.repo.avatarListCalls)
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

func TestRun_CancelledContextSkipsTheSecondPass(t *testing.T) {
	f := newFixture(100)
	f.add(9*day, true)
	key := f.reserve(2*time.Hour, true)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, _ = f.worker.Run(ctx)

	if f.repo.reservationListCalls != 0 {
		t.Error("the reservations must not be read after the shutdown started")
	}
	if !f.hasReservation(key) || !f.storage.objects[key] {
		t.Error("an interrupted run must not touch the abandoned uploads either")
	}
}

func TestRun_AbandonedUploadIsRemoved(t *testing.T) {
	f := newFixture(100)
	stale := f.reserve(2*time.Hour, true)
	fresh := f.reserve(5*time.Minute, true)

	res, err := f.worker.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	if res.OrphansFound != 1 || res.OrphansPurged != 1 || res.OrphansFailed != 0 {
		t.Errorf("unexpected result: %+v", res)
	}
	if f.hasReservation(stale) || f.storage.objects[stale] {
		t.Error("the file and the reservation of an abandoned upload must be removed")
	}
	if !f.hasReservation(fresh) || !f.storage.objects[fresh] {
		t.Error("a recent reservation belongs to an upload that may still be running and must stay")
	}
}

func TestRun_ReservationGracePeriod(t *testing.T) {
	f := newFixture(100)
	justInside := f.reserve(pendingGrace-time.Minute, true)
	justOutside := f.reserve(pendingGrace+time.Minute, true)

	if _, err := f.worker.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}

	if !f.hasReservation(justInside) || !f.storage.objects[justInside] {
		t.Error("a reservation younger than the grace period must stay")
	}
	if f.hasReservation(justOutside) || f.storage.objects[justOutside] {
		t.Error("a reservation older than the grace period must be removed")
	}
}

func TestRun_AbandonedUploadWhileStorageIsDown(t *testing.T) {
	f := newFixture(100)
	key := f.reserve(2*time.Hour, true)
	f.storage.down = true

	res, err := f.worker.Run(context.Background())
	if !errors.Is(err, errStorageDown) {
		t.Fatalf("expected the storage error, got %v", err)
	}
	if res.OrphansPurged != 0 || res.OrphansFailed != 1 {
		t.Errorf("unexpected result: %+v", res)
	}
	if !f.hasReservation(key) || !f.storage.objects[key] {
		t.Fatal("while the storage is down the key must stay: it is the only trace of the file")
	}

	f.storage.down = false

	if _, err := f.worker.Run(context.Background()); err != nil {
		t.Fatalf("the next run must finish the job: %v", err)
	}
	if f.hasReservation(key) || f.storage.objects[key] {
		t.Error("after the storage is back the file and the reservation must be removed")
	}
}

func TestRun_StorageOutageStopsTheSecondPassToo(t *testing.T) {
	f := newFixture(100)

	var keys []string
	for range 5 {
		keys = append(keys, f.reserve(2*time.Hour, true))
	}

	f.storage.down = true

	res, err := f.worker.Run(context.Background())
	if !errors.Is(err, errStorageDown) {
		t.Fatalf("expected the storage error, got %v", err)
	}
	if res.OrphansFailed != maxConsecutiveStorageFailures {
		t.Errorf("the pass must stop after %d consecutive failures, got %+v", maxConsecutiveStorageFailures, res)
	}
	for _, key := range keys {
		if !f.hasReservation(key) {
			t.Fatal("no reservation may be released while the storage is down")
		}
	}
}

func TestRun_AbandonedUploadWithoutFile(t *testing.T) {
	f := newFixture(100)
	key := f.reserve(2*time.Hour, false)

	if _, err := f.worker.Run(context.Background()); err != nil {
		t.Fatalf("run: %v", err)
	}
	if f.hasReservation(key) {
		t.Error("the reservation of a file that does not exist must be removed")
	}
}

func TestRun_AbandonedUploadsProcessAllBatches(t *testing.T) {
	f := newFixture(2)
	for range 5 {
		f.reserve(2*time.Hour, true)
	}

	res, err := f.worker.Run(context.Background())
	if err != nil || res.OrphansPurged != 5 {
		t.Fatalf("expected 5 purged, got %+v, %v", res, err)
	}
	if f.repo.reservationListCalls != 3 {
		t.Errorf("5 reservations in batches of 2 are 3 queries, got %d", f.repo.reservationListCalls)
	}
}

func TestRun_StuckReservationDoesNotBlockTheRest(t *testing.T) {
	f := newFixture(2)
	stuck := f.reserve(2*time.Hour, true)
	f.repo.releaseErr[stuck] = errDBFailure

	var others []string
	for range 3 {
		others = append(others, f.reserve(2*time.Hour, true))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	res, err := f.worker.Run(ctx)
	if err == nil || res.OrphansFailed != 1 || res.OrphansPurged != 3 {
		t.Fatalf("expected 3 purged and 1 failed, got %+v, %v", res, err)
	}
	for _, key := range others {
		if f.hasReservation(key) {
			t.Error("the other reservations must be released")
		}
	}
	if !f.hasReservation(stuck) {
		t.Error("the stuck reservation stays for the next run")
	}
}

func TestRun_BothPassesReportSeparately(t *testing.T) {
	f := newFixture(100)
	f.add(9*day, true)
	f.reserve(2*time.Hour, true)

	res, err := f.worker.Run(context.Background())
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	want := Result{Found: 1, Purged: 1, OrphansFound: 1, OrphansPurged: 1}
	if res != want {
		t.Errorf("got %+v, want %+v", res, want)
	}
}

func TestRun_BothPassesRunEvenWhenTheFirstFails(t *testing.T) {
	f := newFixture(100)
	f.repo.listErr = errDBFailure
	key := f.reserve(2*time.Hour, true)

	if _, err := f.worker.Run(context.Background()); !errors.Is(err, errDBFailure) {
		t.Fatalf("expected the database error, got %v", err)
	}
	if f.hasReservation(key) {
		t.Error("the second pass must still remove the abandoned upload")
	}
}

func TestProcessTask(t *testing.T) {
	task := asynq.NewTask(TypeCleanup, nil)

	t.Run("success", func(t *testing.T) {
		f := newFixture(100)
		a := f.add(9*day, true)

		if err := f.worker.ProcessTask(context.Background(), task); err != nil {
			t.Fatalf("process task: %v", err)
		}
		if f.hasRecord(a) {
			t.Error("the task must run the cleanup")
		}
	})

	t.Run("an error is returned so that asynq retries the task", func(t *testing.T) {
		f := newFixture(100)
		f.add(9*day, true)
		f.repo.listErr = errDBFailure

		if err := f.worker.ProcessTask(context.Background(), task); !errors.Is(err, errDBFailure) {
			t.Fatalf("expected the database error, got %v", err)
		}
	})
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
