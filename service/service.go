// Package service runs Tower rounds on top of PostgreSQL and an external wallet.
//
// Money protocol: the intent is committed to the database before every wallet
// call, wallet calls use stable transaction IDs derived from the round ID, and
// no database lock is held while the wallet is called. State changes are
// compare-and-swap updates on (status, level).
//
//	PENDING_DEBIT --debit ok--> ACTIVE --pick--> ACTIVE / LOST
//	PENDING_DEBIT --insufficient funds--> REJECTED
//	PENDING_DEBIT --debit unknown--> CANCELLING --rollback ok--> CANCELLED
//	ACTIVE --cash out / level 10--> PENDING_CREDIT --credit ok--> CASHED_OUT
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VladChernenko/tower-game-core/fair"
	"github.com/VladChernenko/tower-game-core/game"
	"github.com/VladChernenko/tower-game-core/money"
	"github.com/VladChernenko/tower-game-core/wallet"
)

type Status string

const (
	StatusPendingDebit  Status = "PENDING_DEBIT"
	StatusActive        Status = "ACTIVE"
	StatusPendingCredit Status = "PENDING_CREDIT"
	StatusCancelling    Status = "CANCELLING"
	StatusLost          Status = "LOST"
	StatusCashedOut     Status = "CASHED_OUT"
	StatusRejected      Status = "REJECTED"
	StatusCancelled     Status = "CANCELLED"
)

// Finished reports whether the status is final.
func (s Status) Finished() bool {
	switch s {
	case StatusLost, StatusCashedOut, StatusRejected, StatusCancelled:
		return true
	}
	return false
}

var (
	ErrInvalidInput        = errors.New("service: invalid input")
	ErrActiveRoundExists   = errors.New("service: player already has an unfinished round")
	ErrIdempotencyMismatch = errors.New("service: idempotency key reused with different parameters")
	ErrRoundNotActive      = errors.New("service: round not found or not active")
	ErrConcurrentAction    = errors.New("service: round was changed by a concurrent action")
	ErrRoundCancelled      = errors.New("service: round cancelled, bet refunded")
	ErrWalletUnavailable   = errors.New("service: wallet unavailable, the operation will be completed later")
)

// Round is what the player sees. ServerSeed and Traps are set only once the round is finished.
type Round struct {
	ID             string
	PlayerID       string
	Status         Status
	Difficulty     game.Difficulty
	Bet            money.Money
	Level          int             // safe levels cleared
	Multiplier     game.Multiplier // current multiplier, 0 before the first safe level
	Payout         money.Money     // potential payout while active, the paid amount once cashed out
	ClientSeed     string
	ServerSeedHash string
	ServerSeed     string
	Traps          []int
	CreatedAt      time.Time
}

const walletAttempts = 3

type Service struct {
	db         *pgxpool.Pool
	wallet     wallet.Wallet
	now        func() time.Time
	retryDelay time.Duration
}

func New(db *pgxpool.Pool, w wallet.Wallet) *Service {
	return &Service{db: db, wallet: w, now: time.Now, retryDelay: 100 * time.Millisecond}
}

func (s *Service) StartRound(ctx context.Context, playerID, idempotencyKey string, bet money.Money,
	difficulty game.Difficulty, clientSeed string) (Round, error) {
	if playerID == "" || idempotencyKey == "" {
		return Round{}, fmt.Errorf("%w: empty player id or idempotency key", ErrInvalidInput)
	}
	if _, err := game.NewRound(difficulty, bet); err != nil {
		return Round{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if err := fair.ValidateClientSeed(clientSeed); err != nil {
		return Round{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	serverSeed, err := fair.NewServerSeed()
	if err != nil {
		return Round{}, err
	}

	rec := record{
		ID:             uuid.Must(uuid.NewV7()).String(),
		CreatedAt:      s.now().UTC().Truncate(time.Microsecond), // PostgreSQL precision
		PlayerID:       playerID,
		IdempotencyKey: idempotencyKey,
		Status:         StatusPendingDebit,
		Difficulty:     difficulty,
		Bet:            bet,
		ClientSeed:     clientSeed,
		ServerSeed:     serverSeed,
		ServerSeedHash: fair.HashServerSeed(serverSeed),
	}
	existing, created, err := s.createRound(ctx, rec)
	if err != nil {
		return Round{}, err
	}
	if created {
		return s.debit(ctx, rec)
	}

	if existing.Bet != bet || existing.Difficulty != difficulty || existing.ClientSeed != clientSeed {
		return Round{}, ErrIdempotencyMismatch
	}
	// A retry continues an unfinished start; debit and rollback are idempotent.
	switch existing.Status {
	case StatusPendingDebit:
		return s.debit(ctx, existing)
	case StatusCancelling:
		return s.cancel(ctx, existing)
	}
	return existing.view(), existing.err()
}

func (s *Service) Pick(ctx context.Context, playerID, roundID string, tile int) (Round, error) {
	rec, err := s.activeRound(ctx, playerID, roundID)
	if err != nil {
		return Round{}, err
	}
	if rec.Status != StatusActive {
		return rec.view(), ErrRoundNotActive
	}
	g := rec.game()
	trap := fair.Trap(rec.ServerSeed, rec.ClientSeed, g.Level, g.Difficulty.Tiles())
	if err := g.Pick(tile, trap); err != nil {
		return rec.view(), fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	return s.apply(ctx, rec, g)
}

func (s *Service) CashOut(ctx context.Context, playerID, roundID string) (Round, error) {
	rec, err := s.activeRound(ctx, playerID, roundID)
	if err != nil {
		return Round{}, err
	}
	switch rec.Status {
	case StatusPendingCredit: // a previous payout did not complete: retry it
		return s.credit(ctx, rec)
	case StatusActive:
	default:
		return rec.view(), ErrRoundNotActive
	}
	g := rec.game()
	if err := g.CashOut(); err != nil {
		return rec.view(), err
	}
	return s.apply(ctx, rec, g)
}

// Recover completes rounds stuck in a pending money state for longer than
// olderThan, e.g. after a crash: an unconfirmed debit is rolled back and an
// owed payout is credited. It returns the number of rounds completed.
func (s *Service) Recover(ctx context.Context, olderThan time.Duration) (int, error) {
	recs, err := s.stuckRounds(ctx, s.now().UTC().Add(-olderThan))
	if err != nil {
		return 0, err
	}
	done := 0
	var errs []error
	for _, rec := range recs {
		var r Round
		if rec.Status == StatusPendingCredit {
			r, err = s.credit(ctx, rec)
		} else {
			r, err = s.cancel(ctx, rec)
		}
		if r.Status.Finished() {
			done++
		} else {
			errs = append(errs, fmt.Errorf("round %s: %w", rec.ID, err))
		}
	}
	return done, errors.Join(errs...)
}

// apply stores the result of a pick or cash-out; a cash-out then pays the player.
func (s *Service) apply(ctx context.Context, rec record, g game.Round) (Round, error) {
	next := rec
	next.Level = g.Level
	switch g.Status {
	case game.Active:
		next.Status = StatusActive
	case game.Lost:
		next.Status = StatusLost
	case game.CashedOut:
		next.Status, next.Payout = StatusPendingCredit, g.Payout()
	}
	if err := s.transition(ctx, rec, next); err != nil {
		if errors.Is(err, errStale) {
			err = ErrConcurrentAction
		}
		return rec.view(), err
	}
	if next.Status == StatusPendingCredit {
		return s.credit(ctx, next)
	}
	return next.view(), nil
}

// debit takes the bet for a PENDING_DEBIT round.
func (s *Service) debit(ctx context.Context, rec record) (Round, error) {
	err := s.retry(ctx, func() error {
		return s.wallet.Debit(ctx, debitTxID(rec.ID), rec.PlayerID, rec.Bet)
	})
	switch {
	case err == nil:
		return s.advance(ctx, rec, rec.with(StatusActive))
	case errors.Is(err, wallet.ErrInsufficientFunds):
		return s.advance(ctx, rec, rec.with(StatusRejected))
	case errors.Is(err, wallet.ErrTxRolledBack): // cancelled by a concurrent call or Recover
		return s.reload(ctx, rec)
	case errors.Is(err, wallet.ErrTxConflict):
		return rec.view(), err
	}
	// Unknown outcome: the money may or may not have moved. Never start the
	// round on a guess; cancel it, which refunds the bet if it was taken.
	return s.cancel(ctx, rec)
}

// cancel rolls back the debit of a PENDING_DEBIT or CANCELLING round.
func (s *Service) cancel(ctx context.Context, rec record) (Round, error) {
	if rec.Status == StatusPendingDebit {
		// Persist the decision first, so that no one debits this round again.
		next := rec.with(StatusCancelling)
		if err := s.transition(ctx, rec, next); err != nil {
			if errors.Is(err, errStale) {
				return s.reload(ctx, rec)
			}
			return rec.view(), err
		}
		rec = next
	}
	err := s.retry(ctx, func() error { return s.wallet.Rollback(ctx, debitTxID(rec.ID)) })
	if err != nil {
		return rec.view(), fmt.Errorf("%w: %w", ErrWalletUnavailable, err)
	}
	return s.advance(ctx, rec, rec.with(StatusCancelled))
}

// credit pays a PENDING_CREDIT round. A payout is owed once it is recorded, so
// it is only ever retried with the same txID, never cancelled.
func (s *Service) credit(ctx context.Context, rec record) (Round, error) {
	err := s.retry(ctx, func() error {
		return s.wallet.Credit(ctx, creditTxID(rec.ID), rec.PlayerID, rec.Payout)
	})
	if err != nil {
		return rec.view(), fmt.Errorf("%w: %w", ErrWalletUnavailable, err)
	}
	return s.advance(ctx, rec, rec.with(StatusCashedOut))
}

// advance applies a transition after a wallet call. If another call already
// moved the round on, it reports the current state instead.
func (s *Service) advance(ctx context.Context, from, to record) (Round, error) {
	err := s.transition(ctx, from, to)
	if errors.Is(err, errStale) {
		return s.reload(ctx, from)
	}
	if err != nil {
		return from.view(), err
	}
	return to.view(), to.err()
}

func (s *Service) reload(ctx context.Context, rec record) (Round, error) {
	cur, err := getRound(ctx, s.db, rec.ID, rec.CreatedAt)
	if err != nil {
		return rec.view(), err
	}
	return cur.view(), cur.err()
}

// retry repeats a wallet call with the same txID while its outcome is unknown.
func (s *Service) retry(ctx context.Context, call func() error) error {
	for attempt := 1; ; attempt++ {
		err := call()
		if err == nil || isDefinitive(err) || attempt == walletAttempts {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(s.retryDelay):
		}
	}
}

func isDefinitive(err error) bool {
	return errors.Is(err, wallet.ErrInsufficientFunds) ||
		errors.Is(err, wallet.ErrTxConflict) ||
		errors.Is(err, wallet.ErrTxRolledBack)
}

func debitTxID(roundID string) string  { return "debit:" + roundID }
func creditTxID(roundID string) string { return "credit:" + roundID }

func (r record) game() game.Round {
	return game.Round{Difficulty: r.Difficulty, Bet: r.Bet, Level: r.Level, Status: game.Active}
}

// err is the error reported for a round returned in this state.
func (r record) err() error {
	switch r.Status {
	case StatusRejected:
		return wallet.ErrInsufficientFunds
	case StatusCancelling, StatusCancelled:
		return ErrRoundCancelled
	}
	return nil
}

func (r record) view() Round {
	g := r.game()
	v := Round{
		ID:             r.ID,
		PlayerID:       r.PlayerID,
		Status:         r.Status,
		Difficulty:     r.Difficulty,
		Bet:            r.Bet,
		Level:          r.Level,
		Multiplier:     g.Multiplier(),
		ClientSeed:     r.ClientSeed,
		ServerSeedHash: r.ServerSeedHash,
		CreatedAt:      r.CreatedAt,
	}
	switch r.Status {
	case StatusActive:
		v.Payout = g.Payout()
	case StatusPendingCredit, StatusCashedOut:
		v.Payout = r.Payout
	}
	if r.Status.Finished() {
		traps := fair.Traps(r.ServerSeed, r.ClientSeed, r.Difficulty)
		v.ServerSeed, v.Traps = r.ServerSeed, traps[:]
	}
	return v
}
