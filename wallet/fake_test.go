package wallet

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/VladChernenko/tower-game-core/money"
)

var ctx = context.Background()

func newFake(t *testing.T, balance string) *Fake {
	t.Helper()
	f := NewFake()
	f.Deposit("alice", money.MustParse(balance))
	return f
}

func wantBalance(t *testing.T, f *Fake, want string) {
	t.Helper()
	if got := f.Balance("alice").String(); got != want {
		t.Fatalf("balance = %s, want %s", got, want)
	}
}

func TestDebitIsIdempotent(t *testing.T) {
	f := newFake(t, "100.00")
	for i := 0; i < 3; i++ {
		if err := f.Debit(ctx, "d1", "alice", 1000); err != nil {
			t.Fatal(err)
		}
	}
	wantBalance(t, f, "90.00")
}

func TestCreditIsIdempotent(t *testing.T) {
	f := newFake(t, "0.00")
	for i := 0; i < 3; i++ {
		if err := f.Credit(ctx, "c1", "alice", 1940); err != nil {
			t.Fatal(err)
		}
	}
	wantBalance(t, f, "19.40")
}

func TestInsufficientFundsMovesNothing(t *testing.T) {
	f := newFake(t, "5.00")
	if err := f.Debit(ctx, "d1", "alice", 1000); !errors.Is(err, ErrInsufficientFunds) {
		t.Fatalf("err = %v", err)
	}
	wantBalance(t, f, "5.00")

	// The failed debit is not recorded, so the same txID can succeed later.
	f.Deposit("alice", 500)
	if err := f.Debit(ctx, "d1", "alice", 1000); err != nil {
		t.Fatal(err)
	}
	wantBalance(t, f, "0.00")
}

func TestTxIDReuseWithDifferentParameters(t *testing.T) {
	f := newFake(t, "100.00")
	f.Deposit("bob", 10000)
	if err := f.Debit(ctx, "t1", "alice", 1000); err != nil {
		t.Fatal(err)
	}
	conflicts := []func() error{
		func() error { return f.Debit(ctx, "t1", "alice", 50000) },
		func() error { return f.Debit(ctx, "t1", "bob", 1000) },
		func() error { return f.Credit(ctx, "t1", "alice", 1000) },
	}
	for i, call := range conflicts {
		if err := call(); !errors.Is(err, ErrTxConflict) {
			t.Errorf("conflict %d: err = %v", i, err)
		}
	}
	wantBalance(t, f, "90.00")
	if got := f.Balance("bob").String(); got != "100.00" {
		t.Fatalf("bob balance = %s", got)
	}
}

func TestRollback(t *testing.T) {
	t.Run("refunds a debit once", func(t *testing.T) {
		f := newFake(t, "100.00")
		_ = f.Debit(ctx, "d1", "alice", 1000)
		for i := 0; i < 3; i++ {
			if err := f.Rollback(ctx, "d1"); err != nil {
				t.Fatal(err)
			}
		}
		wantBalance(t, f, "100.00")
		if err := f.Debit(ctx, "d1", "alice", 1000); !errors.Is(err, ErrTxRolledBack) {
			t.Fatalf("debit after rollback: %v", err)
		}
		wantBalance(t, f, "100.00")
	})

	t.Run("arriving before the debit blocks it", func(t *testing.T) {
		f := newFake(t, "100.00")
		if err := f.Rollback(ctx, "d1"); err != nil {
			t.Fatal(err)
		}
		if err := f.Debit(ctx, "d1", "alice", 1000); !errors.Is(err, ErrTxRolledBack) {
			t.Fatalf("late debit: %v", err)
		}
		wantBalance(t, f, "100.00")
	})

	t.Run("cannot cancel a credit", func(t *testing.T) {
		f := newFake(t, "0.00")
		_ = f.Credit(ctx, "c1", "alice", 1000)
		if err := f.Rollback(ctx, "c1"); !errors.Is(err, ErrTxConflict) {
			t.Fatalf("err = %v", err)
		}
		wantBalance(t, f, "10.00")
	})
}

func TestTimeoutAfterApply(t *testing.T) {
	f := newFake(t, "100.00")

	f.FailNext(OpDebit, TimeoutAfterApply)
	if err := f.Debit(ctx, "d1", "alice", 1000); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	wantBalance(t, f, "90.00") // money moved despite the timeout
	if err := f.Debit(ctx, "d1", "alice", 1000); err != nil {
		t.Fatalf("retry: %v", err)
	}
	wantBalance(t, f, "90.00") // retry did not debit twice

	f.FailNext(OpCredit, TimeoutAfterApply)
	if err := f.Credit(ctx, "c1", "alice", 1940); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	wantBalance(t, f, "109.40")
	_ = f.Credit(ctx, "c1", "alice", 1940)
	wantBalance(t, f, "109.40")

	f.FailNext(OpRollback, TimeoutAfterApply)
	_ = f.Debit(ctx, "d2", "alice", 940)
	if err := f.Rollback(ctx, "d2"); !errors.Is(err, ErrTimeout) {
		t.Fatalf("err = %v", err)
	}
	wantBalance(t, f, "109.40")
}

func TestTimeoutBeforeApply(t *testing.T) {
	f := newFake(t, "100.00")
	f.FailNext(OpDebit, TimeoutBeforeApply)
	f.FailNext(OpDebit, TimeoutBeforeApply)
	for i := 0; i < 2; i++ {
		if err := f.Debit(ctx, "d1", "alice", 1000); !errors.Is(err, ErrTimeout) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	wantBalance(t, f, "100.00")
	if err := f.Debit(ctx, "d1", "alice", 1000); err != nil {
		t.Fatal(err)
	}
	wantBalance(t, f, "90.00")
}

func TestCanceledContext(t *testing.T) {
	f := newFake(t, "100.00")
	c, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.Debit(c, "d1", "alice", 1000); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	wantBalance(t, f, "100.00")
}

func TestConcurrentCalls(t *testing.T) {
	f := newFake(t, "100.00")
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() { // the same debit retried concurrently
			defer wg.Done()
			_ = f.Debit(ctx, "same", "alice", 1000)
		}()
		go func(i int) { // distinct credits
			defer wg.Done()
			_ = f.Credit(ctx, fmt.Sprintf("c%d", i), "alice", 1)
		}(i)
	}
	wg.Wait()
	wantBalance(t, f, "90.50")
}
