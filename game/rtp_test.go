package game_test

import (
	"encoding/hex"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/VladChernenko/tower-game-core/fair"
	"github.com/VladChernenko/tower-game-core/game"
	"github.com/VladChernenko/tower-game-core/money"
)

var difficulties = []game.Difficulty{game.Easy, game.Medium, game.Hard}

// TestRTPTable checks exact values and logs the table used in NOTES.md
// (go test ./game -run TestRTPTable -v).
func TestRTPTable(t *testing.T) {
	one := money.MustParse("1.00")
	exact := []struct {
		d    game.Difficulty
		k    int
		bet  money.Money
		want *big.Rat
	}{
		{game.Easy, 1, one, big.NewRat(9675, 10000)},               // 3/4 × 1.29
		{game.Medium, 1, one, big.NewRat(145*2, 300)},              // 2/3 × 1.45
		{game.Hard, 10, one, big.NewRat(97, 100)},                  // 0.97 × 2^10 is exact
		{game.Easy, 1, money.MustParse("0.10"), big.NewRat(9, 10)}, // payout 0.129 floors to 0.12
	}
	for _, c := range exact {
		if got := game.RTP(c.d, c.k, c.bet); got.Cmp(c.want) != 0 {
			t.Errorf("RTP(%s, %d, %s) = %s, want %s", c.d, c.k, c.bet, got.RatString(), c.want.RatString())
		}
	}

	limit := big.NewRat(97, 100)
	header := "| k |"
	for _, d := range difficulties {
		header += fmt.Sprintf(" %s |", d)
	}
	t.Log(header)
	for k := 1; k <= game.Levels; k++ {
		row := fmt.Sprintf("| %d |", k)
		for _, d := range difficulties {
			rtp := game.RTP(d, k, one)
			if rtp.Cmp(limit) > 0 {
				t.Errorf("%s k=%d: RTP %s exceeds 97%%", d, k, rtp.FloatString(6))
			}
			if d == game.Hard && rtp.Cmp(limit) != 0 {
				t.Errorf("HARD k=%d: RTP %s, want exactly 97%%", k, rtp.FloatString(6))
			}
			pct := new(big.Rat).Mul(rtp, big.NewRat(100, 1))
			row += fmt.Sprintf(" %s%% |", pct.FloatString(4))
		}
		t.Log(row)
	}
}

// TestMonteCarloRTP plays rounds through the real engine and trap derivation
// (not the RTP formula) and compares the mean return with the exact RTP.
//
// One round returns R = payout/bet with probability q = p^k and 0 otherwise,
// so the standard error of the mean over N rounds is R·sqrt(q(1-q)/N).
// The tolerance is 5 standard errors: with random seeds a correct game would
// fail with probability below 1e-6, and here seeds come from a fixed PRNG, so
// the test is fully deterministic. A broken game (wrong multiplier, wrong
// level index, a biased or constant trap) moves the mean by far more.
//
// The player always picks tile 0. Picking a random tile would hide a biased
// trap distribution, since a uniform pick survives with (n-1)/n regardless.
func TestMonteCarloRTP(t *testing.T) {
	const rounds = 200_000
	bet := money.MustParse("1.00")
	cases := []struct {
		d game.Difficulty
		k int
	}{
		{game.Easy, 1},
		{game.Medium, 3},
		{game.Hard, 2},
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for _, c := range cases {
		var total money.Money
		for range rounds {
			total += playRound(t, rng, c.d, c.k, bet)
		}
		mean := float64(total) / float64(bet) / rounds

		exact, _ := game.RTP(c.d, c.k, bet).Float64()
		q := math.Pow(float64(c.d.Tiles()-1)/float64(c.d.Tiles()), float64(c.k))
		r := exact / q
		se := r * math.Sqrt(q*(1-q)/rounds)
		t.Logf("%s k=%d: simulated %.4f%%, exact %.4f%%, tolerance ±%.4f%%",
			c.d, c.k, mean*100, exact*100, 5*se*100)
		if math.Abs(mean-exact) > 5*se {
			t.Errorf("%s k=%d: simulated RTP %.5f, exact %.5f, |diff| > 5·SE = %.5f", c.d, c.k, mean, exact, 5*se)
		}
	}
}

// playRound plays one round with a fresh seed, cashing out after k safe
// levels, and returns the payout.
func playRound(t *testing.T, rng *rand.Rand, d game.Difficulty, k int, bet money.Money) money.Money {
	var seed [32]byte
	for i := range seed {
		seed[i] = byte(rng.Uint32())
	}
	serverSeed := hex.EncodeToString(seed[:])

	r, err := game.NewRound(d, bet)
	if err != nil {
		t.Fatal(err)
	}
	for r.Status == game.Active && r.Level < k {
		trap := fair.Trap(serverSeed, "monte-carlo", r.Level, d.Tiles())
		if err := r.Pick(0, trap); err != nil {
			t.Fatal(err)
		}
	}
	if r.Status == game.Active {
		if err := r.CashOut(); err != nil {
			t.Fatal(err)
		}
	}
	return r.Payout()
}
