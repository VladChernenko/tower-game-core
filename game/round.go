package game

import (
	"fmt"

	"github.com/VladChernenko/tower-game-core/money"
)

type Status string

const (
	Active    Status = "ACTIVE"
	Lost      Status = "LOST"
	CashedOut Status = "CASHED_OUT"
)

// Round is the playable state of a round. Trap positions are not stored here:
// the caller supplies the trap of the current level on every pick.
type Round struct {
	Difficulty Difficulty
	Bet        money.Money
	Level      int // safe levels cleared so far, 0..Levels
	Status     Status
}

func NewRound(d Difficulty, bet money.Money) (Round, error) {
	if d.Tiles() == 0 {
		return Round{}, fmt.Errorf("%w: %q", ErrInvalidDifficulty, d)
	}
	if err := ValidateBet(bet); err != nil {
		return Round{}, err
	}
	return Round{Difficulty: d, Bet: bet, Status: Active}, nil
}

// Pick opens a tile on the current level (index r.Level) whose trap is at trap.
// Clearing the last level cashes out automatically.
func (r *Round) Pick(tile, trap int) error {
	if r.Status != Active {
		return ErrRoundNotActive
	}
	if n := r.Difficulty.Tiles(); tile < 0 || tile >= n {
		return fmt.Errorf("%w: %d not in [0, %d)", ErrInvalidTile, tile, n)
	}
	if tile == trap {
		r.Status = Lost
		return nil
	}
	r.Level++
	if r.Level == Levels {
		r.Status = CashedOut
	}
	return nil
}

func (r *Round) CashOut() error {
	if r.Status != Active {
		return ErrRoundNotActive
	}
	if r.Level == 0 {
		return ErrNothingToCashOut
	}
	r.Status = CashedOut
	return nil
}

// Multiplier is the current multiplier, or 0 before the first safe level.
func (r Round) Multiplier() Multiplier {
	if r.Level == 0 {
		return 0
	}
	return r.Difficulty.MultiplierAfter(r.Level)
}

// Payout is what the player receives: the cash-out amount once cashed out,
// the potential cash-out amount while active, and 0 if lost.
func (r Round) Payout() money.Money {
	if r.Status == Lost {
		return 0
	}
	return Payout(r.Bet, r.Multiplier())
}
