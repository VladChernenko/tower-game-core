package service

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/VladChernenko/tower-game-core/game"
	"github.com/VladChernenko/tower-game-core/wallet"
)

// Rule 4: the debit is applied but the answer is lost; the retry with the
// same txID confirms it and the round starts with a single debit.
func TestDebitTimeoutAfterApply(t *testing.T) {
	e := newEnv(t, "100.00")
	e.wallet.FailNext(wallet.OpDebit, wallet.TimeoutAfterApply)
	r := e.start(t, "k1", "10.00", game.Easy)
	if r.Status != StatusActive {
		t.Fatalf("status = %s", r.Status)
	}
	e.wantBalance(t, "90.00")
}

// Rule 4: the debit stays unconfirmed after all retries, so the round is
// cancelled and the bet that was actually taken is refunded.
func TestDebitNeverConfirmed(t *testing.T) {
	e := newEnv(t, "100.00")
	e.wallet.FailNext(wallet.OpDebit, wallet.TimeoutAfterApply)
	for range walletAttempts - 1 {
		e.wallet.FailNext(wallet.OpDebit, wallet.TimeoutBeforeApply)
	}
	r, err := e.svc.StartRound(ctx, e.player, "k1", 1000, game.Easy, "client-seed")
	if !errors.Is(err, ErrRoundCancelled) || r.Status != StatusCancelled {
		t.Fatalf("got %+v, %v", r, err)
	}
	e.wantBalance(t, "100.00")
	e.start(t, "k2", "1.00", game.Easy) // the slot is free
}

// Rule 4: the debit and the rollback both time out. The round stays in
// CANCELLING with its txID recorded, and Recover refunds the bet later.
func TestRollbackUnavailableThenRecover(t *testing.T) {
	e := newEnv(t, "100.00")
	e.wallet.FailNext(wallet.OpDebit, wallet.TimeoutAfterApply)
	for range walletAttempts - 1 {
		e.wallet.FailNext(wallet.OpDebit, wallet.TimeoutBeforeApply)
	}
	for range walletAttempts {
		e.wallet.FailNext(wallet.OpRollback, wallet.TimeoutBeforeApply)
	}
	r, err := e.svc.StartRound(ctx, e.player, "k1", 1000, game.Easy, "client-seed")
	if !errors.Is(err, ErrWalletUnavailable) || r.Status != StatusCancelling {
		t.Fatalf("got %+v, %v", r, err)
	}
	e.wantBalance(t, "90.00") // taken, but the round records it

	if n, err := e.svc.Recover(ctx, 0); err != nil || n < 1 {
		t.Fatalf("Recover = %d, %v", n, err)
	}
	if s := dbStatus(t, r); s != StatusCancelled {
		t.Fatalf("status after recover = %s", s)
	}
	e.wantBalance(t, "100.00")
}

// Rule 4: the credit is applied but the answer is lost; the retry confirms it
// without paying twice.
func TestCreditTimeoutAfterApply(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "10.00", game.Hard)
	r, _ = e.svc.Pick(ctx, e.player, r.ID, safeTile(traps(t, r)[0]))

	e.wallet.FailNext(wallet.OpCredit, wallet.TimeoutAfterApply)
	r, err := e.svc.CashOut(ctx, e.player, r.ID)
	if err != nil || r.Status != StatusCashedOut {
		t.Fatalf("got %+v, %v", r, err)
	}
	e.wantBalance(t, "109.40")
}

// Rule 4: the wallet is down during cash-out. The win stays recorded as
// PENDING_CREDIT and is paid exactly once by a later CashOut call.
func TestCreditUnavailableThenRetry(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "10.00", game.Hard)
	r, _ = e.svc.Pick(ctx, e.player, r.ID, safeTile(traps(t, r)[0]))

	e.wallet.FailNext(wallet.OpCredit, wallet.TimeoutAfterApply)
	for range walletAttempts - 1 {
		e.wallet.FailNext(wallet.OpCredit, wallet.TimeoutBeforeApply)
	}
	r, err := e.svc.CashOut(ctx, e.player, r.ID)
	if !errors.Is(err, ErrWalletUnavailable) || r.Status != StatusPendingCredit || r.Payout.String() != "19.40" {
		t.Fatalf("got %+v, %v", r, err)
	}
	if _, err := e.svc.Pick(ctx, e.player, r.ID, 0); !errors.Is(err, ErrRoundNotActive) {
		t.Fatalf("pick while payout is pending: %v", err)
	}

	r, err = e.svc.CashOut(ctx, e.player, r.ID)
	if err != nil || r.Status != StatusCashedOut {
		t.Fatalf("retry: %+v, %v", r, err)
	}
	e.wantBalance(t, "109.40")
}

// Crash after a successful Debit, before anything else: the round is left in
// PENDING_DEBIT. Recover rolls the debit back.
func TestCrashAfterDebit(t *testing.T) {
	e := newEnv(t, "100.00")
	// The first half of StartRound: the round is stored, then the bet is taken.
	rec := record{
		ID: uuid.NewString(), CreatedAt: time.Now().UTC().Truncate(time.Microsecond),
		PlayerID: e.player, IdempotencyKey: "k1", Status: StatusPendingDebit,
		Difficulty: game.Easy, Bet: 1000, ClientSeed: "c", ServerSeed: "s", ServerSeedHash: "h",
	}
	if _, _, err := e.svc.createRound(ctx, rec); err != nil {
		t.Fatal(err)
	}
	if err := e.wallet.Debit(ctx, debitTxID(rec.ID), rec.PlayerID, rec.Bet); err != nil {
		t.Fatal(err)
	}
	e.wantBalance(t, "90.00")
	// --- process dies here ---

	if n, err := e.svc.Recover(ctx, 0); err != nil || n < 1 {
		t.Fatalf("Recover = %d, %v", n, err)
	}
	if s := dbStatus(t, rec.view()); s != StatusCancelled {
		t.Fatalf("status = %s", s)
	}
	e.wantBalance(t, "100.00")
}

// Crash after the payout was recorded, before the credit: Recover pays it.
func TestCrashBeforeCredit(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "10.00", game.Hard)
	r, _ = e.svc.Pick(ctx, e.player, r.ID, safeTile(traps(t, r)[0]))
	for range walletAttempts {
		e.wallet.FailNext(wallet.OpCredit, wallet.TimeoutBeforeApply)
	}
	if _, err := e.svc.CashOut(ctx, e.player, r.ID); !errors.Is(err, ErrWalletUnavailable) {
		t.Fatalf("cash out: %v", err)
	}
	// --- the player never comes back ---

	if n, err := e.svc.Recover(ctx, 0); err != nil || n < 1 {
		t.Fatalf("Recover = %d, %v", n, err)
	}
	if s := dbStatus(t, r); s != StatusCashedOut {
		t.Fatalf("status = %s", s)
	}
	e.wantBalance(t, "109.40")
}
