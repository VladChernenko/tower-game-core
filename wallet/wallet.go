// Package wallet defines the external wallet contract and an in-memory fake.
package wallet

import (
	"context"
	"errors"

	"github.com/VladChernenko/tower-game-core/money"
)

// Wallet is an external wallet. Every call is idempotent by txID:
// repeating a call never moves money twice.
type Wallet interface {
	// Debit takes amount from the player. May return ErrInsufficientFunds.
	Debit(ctx context.Context, txID, playerID string, amount money.Money) error
	Credit(ctx context.Context, txID, playerID string, amount money.Money) error
	// Rollback cancels an earlier Debit with this txID, if it happened.
	Rollback(ctx context.Context, txID string) error
}

var (
	// ErrInsufficientFunds is definitive: no money moved.
	ErrInsufficientFunds = errors.New("wallet: insufficient funds")
	// ErrTimeout is ambiguous: the operation may or may not have been applied.
	ErrTimeout = errors.New("wallet: timeout")
	// ErrTxConflict means the txID was already used with different parameters.
	ErrTxConflict = errors.New("wallet: transaction id reused with different parameters")
	// ErrTxRolledBack means a Debit arrived for a txID that was already rolled back.
	ErrTxRolledBack = errors.New("wallet: transaction already rolled back")
)
