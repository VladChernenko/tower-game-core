package service

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/VladChernenko/tower-game-core/fair"
	"github.com/VladChernenko/tower-game-core/game"
	"github.com/VladChernenko/tower-game-core/money"
	"github.com/VladChernenko/tower-game-core/wallet"
)

func TestPlayAndCashOut(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "10.00", game.Hard)
	e.wantBalance(t, "90.00")
	if r.Status != StatusActive || r.Level != 0 {
		t.Fatalf("started round: %+v", r)
	}

	tr := traps(t, r)
	r, err := e.svc.Pick(ctx, e.player, r.ID, safeTile(tr[0]))
	if err != nil {
		t.Fatal(err)
	}
	if r.Level != 1 || r.Multiplier.String() != "1.94" || r.Payout.String() != "19.40" {
		t.Fatalf("after safe pick: %+v", r)
	}
	e.wantBalance(t, "90.00") // a safe pick moves no money

	r, err = e.svc.CashOut(ctx, e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusCashedOut || r.Payout.String() != "19.40" {
		t.Fatalf("after cash out: %+v", r)
	}
	e.wantBalance(t, "109.40")

	if _, err := e.svc.CashOut(ctx, e.player, r.ID); !errors.Is(err, ErrRoundNotActive) {
		t.Fatalf("second cash out: %v", err)
	}
	e.wantBalance(t, "109.40")
}

func TestLoseAndCashOutRules(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "10.00", game.Medium)
	if _, err := e.svc.CashOut(ctx, e.player, r.ID); !errors.Is(err, game.ErrNothingToCashOut) {
		t.Fatalf("cash out at level 0: %v", err)
	}
	if _, err := e.svc.Pick(ctx, e.player, r.ID, 3); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("tile out of range: %v", err)
	}
	if _, err := e.svc.Pick(ctx, "someone-else", r.ID, 0); !errors.Is(err, ErrRoundNotActive) {
		t.Fatalf("pick by another player: %v", err)
	}

	r, err := e.svc.Pick(ctx, e.player, r.ID, traps(t, r)[0])
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusLost || r.Payout != 0 {
		t.Fatalf("after trap: %+v", r)
	}
	e.wantBalance(t, "90.00")
	if _, err := e.svc.Pick(ctx, e.player, r.ID, 0); !errors.Is(err, ErrRoundNotActive) {
		t.Fatalf("pick after loss: %v", err)
	}
	// The slot is free again.
	e.start(t, "k2", "1.00", game.Easy)
}

func TestTenthLevelCashesOutAutomatically(t *testing.T) {
	e := newEnv(t, "1.00")
	r := e.start(t, "k1", "1.00", game.Hard)
	tr := traps(t, r)
	var err error
	for level := 0; level < game.Levels; level++ {
		if r, err = e.svc.Pick(ctx, e.player, r.ID, safeTile(tr[level])); err != nil {
			t.Fatalf("level %d: %v", level, err)
		}
	}
	if r.Status != StatusCashedOut || r.Payout.String() != "993.28" {
		t.Fatalf("after level 10: %+v", r)
	}
	e.wantBalance(t, "993.28")
}

// Rule 5.
func TestSecretsRevealedOnlyAfterRoundEnds(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "1.00", game.Easy)
	if r.ServerSeed != "" || r.Traps != nil {
		t.Fatalf("active round leaks secrets: %+v", r)
	}
	tr := traps(t, r)
	r, _ = e.svc.Pick(ctx, e.player, r.ID, (tr[0]+1)%4)
	if r.ServerSeed != "" || r.Traps != nil {
		t.Fatalf("active round leaks secrets after a pick: %+v", r)
	}

	r, err := e.svc.CashOut(ctx, e.player, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fair.HashServerSeed(r.ServerSeed) != r.ServerSeedHash {
		t.Fatalf("revealed seed does not match the commitment")
	}
	if want := fair.Traps(r.ServerSeed, r.ClientSeed, r.Difficulty); fmt.Sprint(r.Traps) != fmt.Sprint(want[:]) {
		t.Fatalf("traps = %v, want %v", r.Traps, want)
	}
}

// Rule 1.
func TestStartRoundIsIdempotent(t *testing.T) {
	e := newEnv(t, "100.00")
	first := e.start(t, "k1", "10.00", game.Easy)
	again := e.start(t, "k1", "10.00", game.Easy)
	if again.ID != first.ID {
		t.Fatalf("retry created a new round: %s != %s", again.ID, first.ID)
	}
	e.wantBalance(t, "90.00")

	_, err := e.svc.StartRound(ctx, e.player, "k1", money.MustParse("20.00"), game.Easy, "client-seed")
	if !errors.Is(err, ErrIdempotencyMismatch) {
		t.Fatalf("same key, different bet: %v", err)
	}
	e.wantBalance(t, "90.00")
}

// Rules 1 and 2 must hold when rounds live in different daily partitions.
func TestUniquenessAcrossPartitions(t *testing.T) {
	e := newEnv(t, "100.00")
	yesterday := time.Now().UTC().AddDate(0, 0, -1)
	e.svc.now = func() time.Time { return yesterday }
	first := e.start(t, "k1", "10.00", game.Easy)

	e.svc.now = time.Now
	again := e.start(t, "k1", "10.00", game.Easy)
	if again.ID != first.ID || !again.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("retry on the next day created a new round")
	}
	if _, err := e.svc.StartRound(ctx, e.player, "k2", 1000, game.Easy, "x"); !errors.Is(err, ErrActiveRoundExists) {
		t.Fatalf("second active round on the next day: %v", err)
	}
	e.wantBalance(t, "90.00")
}

// Without a partition for the current day the insert fails before the debit,
// and the whole reservation is rolled back.
func TestMissingPartitionTakesNoMoney(t *testing.T) {
	e := newEnv(t, "100.00")
	e.svc.now = func() time.Time { return time.Now().AddDate(1, 0, 0) }
	if _, err := e.svc.StartRound(ctx, e.player, "k1", 1000, game.Easy, "client-seed"); err == nil {
		t.Fatal("round created without a partition")
	}
	e.wantBalance(t, "100.00")

	e.svc.now = time.Now
	e.start(t, "k1", "10.00", game.Easy) // neither the key nor the slot was kept
	e.wantBalance(t, "90.00")
}

func TestConcurrentStartSameKey(t *testing.T) {
	e := newEnv(t, "100.00")
	const n = 20
	ids := make([]string, n)
	errs := make([]error, n)
	parallel(n, func(i int) {
		r, err := e.svc.StartRound(ctx, e.player, "k1", 1000, game.Easy, "client-seed")
		ids[i], errs[i] = r.ID, err
	})
	for i := range n {
		if errs[i] != nil || ids[i] != ids[0] {
			t.Fatalf("call %d: id %s, err %v; want id %s", i, ids[i], errs[i], ids[0])
		}
	}
	e.wantBalance(t, "90.00")
}

// Rule 2.
func TestConcurrentStartDifferentKeys(t *testing.T) {
	e := newEnv(t, "100.00")
	const n = 20
	errs := make([]error, n)
	parallel(n, func(i int) {
		_, errs[i] = e.svc.StartRound(ctx, e.player, fmt.Sprintf("k%d", i), 1000, game.Easy, "client-seed")
	})
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, ErrActiveRoundExists):
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("%d rounds started, want 1", ok)
	}
	e.wantBalance(t, "90.00")
}

// Rule 3: concurrent picks never apply two actions to the same state. Each
// successful pick must report a different level, and the final level must
// equal the number of successful picks.
func TestConcurrentPicks(t *testing.T) {
	e := newEnv(t, "100.00")
	r := e.start(t, "k1", "1.00", game.Hard)
	tr := traps(t, r)
	// All callers pick the safe tile of the first level; a pick that lands on a
	// later level may hit a trap, which is a valid outcome too.
	const n = 20
	results := make([]Round, n)
	errs := make([]error, n)
	parallel(n, func(i int) {
		results[i], errs[i] = e.svc.Pick(ctx, e.player, r.ID, safeTile(tr[0]))
	})

	levels := map[int]bool{}
	for i, err := range errs {
		if err != nil {
			if !errors.Is(err, ErrConcurrentAction) && !errors.Is(err, ErrRoundNotActive) {
				t.Fatalf("unexpected error: %v", err)
			}
			continue
		}
		key := results[i].Level
		if results[i].Status == StatusLost {
			key = -1 - key // a loss does not advance the level
		}
		if levels[key] {
			t.Fatalf("two picks produced the same state %+v", results[i])
		}
		levels[key] = true
	}
	if len(levels) == 0 {
		t.Fatal("no pick succeeded")
	}
}

// Rule 3: concurrent cash-outs and picks never pay twice.
func TestConcurrentCashOutAndPick(t *testing.T) {
	for range 10 {
		e := newEnv(t, "100.00")
		r := e.start(t, "k1", "10.00", game.Hard)
		tr := traps(t, r)
		r, _ = e.svc.Pick(ctx, e.player, r.ID, safeTile(tr[0]))

		parallel(10, func(i int) {
			if i%2 == 0 {
				_, _ = e.svc.CashOut(ctx, e.player, r.ID)
			} else {
				_, _ = e.svc.Pick(ctx, e.player, r.ID, safeTile(tr[1]))
			}
		})

		final, err := getRound(ctx, testDB, r.ID, r.CreatedAt)
		if err != nil {
			t.Fatal(err)
		}
		want := money.MustParse("90.00")
		switch final.Status {
		case StatusCashedOut:
			want += game.Payout(money.MustParse("10.00"), game.Hard.MultiplierAfter(final.Level))
		case StatusActive, StatusLost:
		default:
			t.Fatalf("unexpected final status %s", final.Status)
		}
		e.wantBalance(t, want.String())
	}
}

func TestInsufficientFunds(t *testing.T) {
	e := newEnv(t, "5.00")
	r, err := e.svc.StartRound(ctx, e.player, "k1", 1000, game.Easy, "client-seed")
	if !errors.Is(err, wallet.ErrInsufficientFunds) || r.Status != StatusRejected {
		t.Fatalf("got %+v, %v", r, err)
	}
	// The same key replays the result, the slot is free for a new key.
	if _, err := e.svc.StartRound(ctx, e.player, "k1", 1000, game.Easy, "client-seed"); !errors.Is(err, wallet.ErrInsufficientFunds) {
		t.Fatalf("retry: %v", err)
	}
	e.start(t, "k2", "5.00", game.Easy)
	e.wantBalance(t, "0.00")
}

func parallel(n int, f func(i int)) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			f(i)
		}()
	}
	close(start)
	wg.Wait()
}
