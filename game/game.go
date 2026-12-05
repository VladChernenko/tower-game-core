// Package game contains the pure Tower rules: difficulties, multipliers,
// payouts and round state transitions. It has no I/O and no randomness.
package game

import (
	"errors"
	"fmt"

	"github.com/VladChernenko/tower-game-core/money"
)

// Levels is the height of the tower.
const Levels = 10

const (
	MinBet money.Money = 10     // 0.10
	MaxBet money.Money = 100000 // 1000.00
)

var (
	ErrInvalidDifficulty = errors.New("game: invalid difficulty")
	ErrInvalidBet        = errors.New("game: bet must be between 0.10 and 1000.00")
	ErrInvalidTile       = errors.New("game: tile out of range")
	ErrRoundNotActive    = errors.New("game: round is not active")
	ErrNothingToCashOut  = errors.New("game: cash out requires at least one safe level")
)

type Difficulty string

const (
	Easy   Difficulty = "EASY"
	Medium Difficulty = "MEDIUM"
	Hard   Difficulty = "HARD"
)

func ParseDifficulty(s string) (Difficulty, error) {
	d := Difficulty(s)
	if d.Tiles() == 0 {
		return "", fmt.Errorf("%w: %q", ErrInvalidDifficulty, s)
	}
	return d, nil
}

// Tiles returns the number of tiles per level, or 0 for an unknown difficulty.
func (d Difficulty) Tiles() int {
	switch d {
	case Easy:
		return 4
	case Medium:
		return 3
	case Hard:
		return 2
	}
	return 0
}

func ValidateBet(bet money.Money) error {
	if bet < MinBet || bet > MaxBet {
		return fmt.Errorf("%w: %s", ErrInvalidBet, bet)
	}
	return nil
}

// Multiplier is a multiplier in hundredths: 194 means x1.94.
type Multiplier int64

func (m Multiplier) String() string {
	return fmt.Sprintf("%d.%02d", m/100, m%100)
}

// MultiplierAfter returns m(k) = floor_to_2_decimals(0.97 / p^k) for k safe levels.
// With p = (n-1)/n this is exactly floor(97 * n^k / (n-1)^k) hundredths,
// computed in integers because 0.97/0.5 in float64 floors to 1.93.
// It panics for k outside 1..Levels.
func (d Difficulty) MultiplierAfter(k int) Multiplier {
	if k < 1 || k > Levels {
		panic(fmt.Sprintf("game: multiplier for %d levels", k))
	}
	n := int64(d.Tiles())
	num, den := int64(97), int64(1)
	for i := 0; i < k; i++ {
		num *= n
		den *= n - 1
	}
	return Multiplier(num / den)
}

// Payout returns floor_to_2_decimals(bet × m). Max value 100000 × 99328 fits int64 easily.
func Payout(bet money.Money, m Multiplier) money.Money {
	return money.Money(int64(bet) * int64(m) / 100)
}
