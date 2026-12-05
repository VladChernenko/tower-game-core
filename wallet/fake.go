package wallet

import (
	"context"
	"sync"

	"github.com/VladChernenko/tower-game-core/money"
)

type Op string

const (
	OpDebit    Op = "DEBIT"
	OpCredit   Op = "CREDIT"
	OpRollback Op = "ROLLBACK"
)

// Fault is an injected failure for the next call of an operation.
type Fault int

const (
	// TimeoutBeforeApply returns ErrTimeout without touching any money.
	TimeoutBeforeApply Fault = iota + 1
	// TimeoutAfterApply runs the operation and then returns ErrTimeout whatever
	// its result was: the money may have moved but the caller did not get an answer.
	TimeoutAfterApply
)

type tx struct {
	op       Op
	playerID string
	amount   money.Money
}

// Fake is a thread-safe in-memory Wallet for tests.
//
// Semantics beyond the interface contract:
//   - a failed Debit (insufficient funds) is not recorded, so it may be retried;
//   - Rollback of an unknown txID remembers it, and a later Debit with that
//     txID fails with ErrTxRolledBack instead of taking the money;
//   - reusing a txID with a different operation, player or amount fails with ErrTxConflict.
type Fake struct {
	mu         sync.Mutex
	balances   map[string]money.Money
	txs        map[string]tx
	rolledBack map[string]bool
	faults     map[Op][]Fault
}

var _ Wallet = (*Fake)(nil)

func NewFake() *Fake {
	return &Fake{
		balances:   make(map[string]money.Money),
		txs:        make(map[string]tx),
		rolledBack: make(map[string]bool),
		faults:     make(map[Op][]Fault),
	}
}

// Deposit adds money to a player's balance outside of any transaction.
func (f *Fake) Deposit(playerID string, amount money.Money) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.balances[playerID] += amount
}

func (f *Fake) Balance(playerID string) money.Money {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.balances[playerID]
}

// FailNext queues a fault for the next call of op. Faults are consumed in order.
func (f *Fake) FailNext(op Op, fault Fault) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.faults[op] = append(f.faults[op], fault)
}

func (f *Fake) Debit(ctx context.Context, txID, playerID string, amount money.Money) error {
	return f.call(ctx, OpDebit, func() error {
		if f.rolledBack[txID] {
			return ErrTxRolledBack
		}
		if done, err := f.replay(txID, tx{OpDebit, playerID, amount}); done {
			return err
		}
		if f.balances[playerID] < amount {
			return ErrInsufficientFunds
		}
		f.balances[playerID] -= amount
		f.txs[txID] = tx{OpDebit, playerID, amount}
		return nil
	})
}

func (f *Fake) Credit(ctx context.Context, txID, playerID string, amount money.Money) error {
	return f.call(ctx, OpCredit, func() error {
		if done, err := f.replay(txID, tx{OpCredit, playerID, amount}); done {
			return err
		}
		f.balances[playerID] += amount
		f.txs[txID] = tx{OpCredit, playerID, amount}
		return nil
	})
}

func (f *Fake) Rollback(ctx context.Context, txID string) error {
	return f.call(ctx, OpRollback, func() error {
		if f.rolledBack[txID] {
			return nil
		}
		t, ok := f.txs[txID]
		if ok && t.op != OpDebit {
			return ErrTxConflict
		}
		if ok {
			f.balances[t.playerID] += t.amount
		}
		f.rolledBack[txID] = true
		return nil
	})
}

// replay reports whether txID was already applied and, if so, the result of the repeated call.
func (f *Fake) replay(txID string, want tx) (bool, error) {
	got, ok := f.txs[txID]
	if !ok {
		return false, nil
	}
	if got != want {
		return true, ErrTxConflict
	}
	return true, nil
}

// call runs apply under the lock, honouring context cancellation and injected faults.
func (f *Fake) call(ctx context.Context, op Op, apply func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()

	var fault Fault
	if q := f.faults[op]; len(q) > 0 {
		fault, f.faults[op] = q[0], q[1:]
	}
	switch fault {
	case TimeoutBeforeApply:
		return ErrTimeout
	case TimeoutAfterApply:
		_ = apply()
		return ErrTimeout
	}
	return apply()
}
