package transferservice

import (
	"context"
	"errors"
	"maps"
	"testing"

	"go_home/internal/domain/entity"
	"go_home/internal/event"
	apperrors "go_home/pkg/errors"
	"go_home/pkg/logger"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

func dec(s string) decimal.Decimal { return decimal.RequireFromString(s) }

type fakeRepo struct {
	balances map[uuid.UUID]decimal.Decimal
	calls    []string

	lockErr   error
	debitErr  error
	creditErr error
}

func (r *fakeRepo) LockUsers(_ context.Context, a, b uuid.UUID) (int, error) {
	r.calls = append(r.calls, "lock")
	if r.lockErr != nil {
		return 0, r.lockErr
	}

	n := 0
	for _, id := range []uuid.UUID{a, b} {
		if _, ok := r.balances[id]; ok {
			n++
		}
	}

	return n, nil
}

func (r *fakeRepo) Debit(_ context.Context, id uuid.UUID, amount decimal.Decimal) (decimal.Decimal, error) {
	r.calls = append(r.calls, "debit")
	if r.debitErr != nil {
		return decimal.Zero, r.debitErr
	}

	balance, ok := r.balances[id]
	if !ok {
		return decimal.Zero, apperrors.ErrNotFoundUser
	}
	if balance.LessThan(amount) {
		return decimal.Zero, apperrors.ErrInsufficientFunds
	}

	r.balances[id] = balance.Sub(amount)

	return r.balances[id], nil
}

func (r *fakeRepo) Credit(_ context.Context, id uuid.UUID, amount decimal.Decimal) error {
	r.calls = append(r.calls, "credit")
	if r.creditErr != nil {
		return r.creditErr
	}

	balance, ok := r.balances[id]
	if !ok {
		return apperrors.ErrNotFoundUser
	}

	r.balances[id] = balance.Add(amount)

	return nil
}

type fakeTx struct {
	repo      *fakeRepo
	started   int
	commitErr error
}

func (t *fakeTx) WithinTx(ctx context.Context, fn func(ctx context.Context) error) error {
	t.started++
	snapshot := maps.Clone(t.repo.balances)

	if err := fn(ctx); err != nil {
		t.repo.balances = snapshot

		return err
	}
	if t.commitErr != nil {
		t.repo.balances = snapshot

		return t.commitErr
	}

	return nil
}

type fakePublisher struct {
	events []event.TransferCompleted
	err    error
}

func (p *fakePublisher) PublishTransferCompleted(_ context.Context, e event.TransferCompleted) error {
	if p.err != nil {
		return p.err
	}

	p.events = append(p.events, e)

	return nil
}

type fixture struct {
	svc          *TransferService
	repo         *fakeRepo
	tx           *fakeTx
	publisher    *fakePublisher
	payer, payee uuid.UUID
}

func newFixture(payerBalance, payeeBalance string) *fixture {
	payer, payee := uuid.New(), uuid.New()
	repo := &fakeRepo{balances: map[uuid.UUID]decimal.Decimal{
		payer: dec(payerBalance),
		payee: dec(payeeBalance),
	}}
	tx := &fakeTx{repo: repo}
	publisher := &fakePublisher{}

	return &fixture{
		svc:       NewTransferService(tx, repo, publisher, &logger.Logger{Logger: zap.NewNop()}),
		repo:      repo,
		tx:        tx,
		publisher: publisher,
		payer:     payer,
		payee:     payee,
	}
}

func (f *fixture) transfer(amount decimal.Decimal) (entity.TransferResult, error) {
	return f.svc.Transfer(context.Background(), entity.TransferRequest{
		FromUserID: f.payer,
		ToUserID:   f.payee,
		Amount:     amount,
	})
}

func (f *fixture) balances(t *testing.T, payer, payee string) {
	t.Helper()

	if got := f.repo.balances[f.payer]; !got.Equal(dec(payer)) {
		t.Errorf("payer balance: got %s, want %s", got, payer)
	}
	if got := f.repo.balances[f.payee]; !got.Equal(dec(payee)) {
		t.Errorf("payee balance: got %s, want %s", got, payee)
	}
}

func TestTransfer_Success(t *testing.T) {
	f := newFixture("100.00", "5.00")

	result, err := f.transfer(dec("20.51"))
	if err != nil {
		t.Fatalf("transfer: %v", err)
	}

	if !result.Balance.Equal(dec("79.49")) || !result.Amount.Equal(dec("20.51")) {
		t.Errorf("unexpected result: %+v", result)
	}
	f.balances(t, "79.49", "25.51")

	if f.tx.started != 1 {
		t.Errorf("one transfer is one transaction, got %d", f.tx.started)
	}
	if got := f.repo.calls; len(got) != 3 || got[0] != "lock" || got[1] != "debit" || got[2] != "credit" {
		t.Errorf("rows must be locked before any update: %v", got)
	}
}

func TestTransfer_RejectedBeforeTheTransaction(t *testing.T) {
	tests := []struct {
		name   string
		amount decimal.Decimal
		self   bool
	}{
		{"zero", dec("0"), false},
		{"negative", dec("-1"), false},
		{"three decimal places", dec("1.001"), false},
		{"above the numeric(12,2) limit", dec("10000000000"), false},
		{"huge exponent is rejected without heavy arithmetic", decimal.New(1, 1_000_000), false},
		{"to yourself", dec("1.00"), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture("100.00", "5.00")
			if tt.self {
				f.payee = f.payer
			}

			if _, err := f.transfer(tt.amount); !errors.Is(err, apperrors.ErrInvalidArgument) {
				t.Fatalf("expected ErrInvalidArgument, got %v", err)
			}
			if f.tx.started != 0 || len(f.repo.calls) != 0 {
				t.Error("an invalid request must not open a transaction or touch the repository")
			}
		})
	}
}

func TestTransfer_UserNotFound(t *testing.T) {
	t.Run("recipient does not exist", func(t *testing.T) {
		f := newFixture("100.00", "5.00")
		f.payee = uuid.New()

		if _, err := f.transfer(dec("1.00")); !errors.Is(err, apperrors.ErrNotFoundUser) {
			t.Fatalf("expected ErrNotFoundUser, got %v", err)
		}
		if len(f.repo.calls) != 1 || f.repo.calls[0] != "lock" {
			t.Errorf("nothing may be debited when a user is missing: %v", f.repo.calls)
		}
		if got := f.repo.balances[f.payer]; !got.Equal(dec("100.00")) {
			t.Errorf("payer balance changed: %s", got)
		}
	})

	t.Run("sender does not exist (for example deleted)", func(t *testing.T) {
		f := newFixture("100.00", "5.00")
		f.payer = uuid.New()

		if _, err := f.transfer(dec("1.00")); !errors.Is(err, apperrors.ErrNotFoundUser) {
			t.Fatalf("expected ErrNotFoundUser, got %v", err)
		}
	})
}

func TestTransfer_InsufficientFunds(t *testing.T) {
	t.Run("one cent more than the balance", func(t *testing.T) {
		f := newFixture("10.00", "0.00")

		if _, err := f.transfer(dec("10.01")); !errors.Is(err, apperrors.ErrInsufficientFunds) {
			t.Fatalf("expected ErrInsufficientFunds, got %v", err)
		}
		f.balances(t, "10.00", "0.00")

		for _, call := range f.repo.calls {
			if call == "credit" {
				t.Error("the recipient must not be credited when the debit failed")
			}
		}
	})

	t.Run("the exact balance can be transferred", func(t *testing.T) {
		f := newFixture("10.00", "0.00")

		result, err := f.transfer(dec("10.00"))
		if err != nil {
			t.Fatalf("transfer: %v", err)
		}
		if !result.Balance.IsZero() {
			t.Errorf("payer must end with zero, got %s", result.Balance)
		}
		f.balances(t, "0.00", "10.00")
	})
}

func TestTransfer_CreditFailureRollsBackTheDebit(t *testing.T) {
	tests := []struct {
		name      string
		creditErr error
		want      error
	}{
		{"recipient disappeared", apperrors.ErrNotFoundUser, apperrors.ErrNotFoundUser},
		{"recipient balance would overflow", apperrors.ErrInvalidArgument, apperrors.ErrInvalidArgument},
		{"database failure", errors.New("db down"), apperrors.ErrInternal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture("100.00", "5.00")
			f.repo.creditErr = tt.creditErr

			if _, err := f.transfer(dec("30.00")); !errors.Is(err, tt.want) {
				t.Fatalf("expected %v, got %v", tt.want, err)
			}
			f.balances(t, "100.00", "5.00")
		})
	}
}

func TestTransfer_DatabaseFailuresAreInternal(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*fixture)
	}{
		{"lock fails", func(f *fixture) { f.repo.lockErr = errors.New("db down") }},
		{"debit fails", func(f *fixture) { f.repo.debitErr = errors.New("db down") }},
		{"commit fails", func(f *fixture) { f.tx.commitErr = errors.New("connection lost") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture("100.00", "5.00")
			tt.setup(f)

			_, err := f.transfer(dec("1.00"))
			if !errors.Is(err, apperrors.ErrInternal) {
				t.Fatalf("expected ErrInternal, got %v", err)
			}
			if errors.Is(err, apperrors.ErrInsufficientFunds) || errors.Is(err, apperrors.ErrNotFoundUser) {
				t.Error("a database failure must not look like a business error")
			}
			f.balances(t, "100.00", "5.00")
		})
	}
}

func TestTransfer_MoneyIsExact(t *testing.T) {
	f := newFixture("1.00", "0.00")
	total := f.repo.balances[f.payer].Add(f.repo.balances[f.payee])

	for i := 1; i <= 10; i++ {
		if _, err := f.transfer(dec("0.10")); err != nil {
			t.Fatalf("transfer %d: %v", i, err)
		}
	}
	f.balances(t, "0.00", "1.00")

	if _, err := f.transfer(dec("0.01")); !errors.Is(err, apperrors.ErrInsufficientFunds) {
		t.Fatalf("an empty balance must reject any transfer, got %v", err)
	}

	if sum := f.repo.balances[f.payer].Add(f.repo.balances[f.payee]); !sum.Equal(total) {
		t.Errorf("the total changed: %s -> %s", total, sum)
	}
}

func TestTransfer_PublishesEventAfterCommit(t *testing.T) {
	f := newFixture("100.00", "5.00")

	if _, err := f.transfer(dec("20.51")); err != nil {
		t.Fatalf("transfer: %v", err)
	}

	if len(f.publisher.events) != 1 {
		t.Fatalf("expected one event, got %d", len(f.publisher.events))
	}

	got := f.publisher.events[0]
	if got.FromUserID != f.payer || got.ToUserID != f.payee || !got.Amount.Equal(dec("20.51")) || got.EventID == uuid.Nil {
		t.Errorf("unexpected event: %+v", got)
	}
}

func TestTransfer_NoEventWhenTransferFails(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fixture)
	}{
		{"insufficient funds", func(f *fixture) { f.repo.balances[f.payer] = dec("1.00") }},
		{"credit fails", func(f *fixture) { f.repo.creditErr = errors.New("boom") }},
		{"commit fails", func(f *fixture) { f.tx.commitErr = errors.New("connection lost") }},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture("100.00", "5.00")
			tt.setup(f)

			if _, err := f.transfer(dec("20.00")); err == nil {
				t.Fatal("expected an error")
			}
			if len(f.publisher.events) != 0 {
				t.Errorf("a rolled back transfer must not publish an event, got %d", len(f.publisher.events))
			}
		})
	}
}

func TestTransfer_PublishFailureDoesNotFailTheTransfer(t *testing.T) {
	f := newFixture("100.00", "5.00")
	f.publisher.err = errors.New("kafka is down")

	if _, err := f.transfer(dec("20.00")); err != nil {
		t.Fatalf("a committed transfer must succeed even if publishing fails: %v", err)
	}
	f.balances(t, "80.00", "25.00")
}
