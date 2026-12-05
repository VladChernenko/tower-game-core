package game

import (
	"errors"
	"math/big"
	"testing"

	"github.com/VladChernenko/tower-game-core/money"
)

func TestMultipliers(t *testing.T) {
	want := map[Difficulty][Levels]string{
		Easy:   {"1.29", "1.72", "2.29", "3.06", "4.08", "5.45", "7.26", "9.68", "12.91", "17.22"},
		Medium: {"1.45", "2.18", "3.27", "4.91", "7.36", "11.04", "16.57", "24.86", "37.29", "55.93"},
		Hard:   {"1.94", "3.88", "7.76", "15.52", "31.04", "62.08", "124.16", "248.32", "496.64", "993.28"},
	}
	for d, row := range want {
		for k := 1; k <= Levels; k++ {
			if got := d.MultiplierAfter(k).String(); got != row[k-1] {
				t.Errorf("%s m(%d) = %s, want %s", d, k, got, row[k-1])
			}
		}
	}
}

// TestMultipliersMatchSpecFormula evaluates the README formula
// floor_to_2_decimals(0.97 / p^k) with exact rationals, independently of
// the integer shortcut used in MultiplierAfter.
func TestMultipliersMatchSpecFormula(t *testing.T) {
	for _, d := range []Difficulty{Easy, Medium, Hard} {
		n := int64(d.Tiles())
		p := big.NewRat(n-1, n)
		for k := 1; k <= Levels; k++ {
			m := big.NewRat(97, 100)
			for i := 0; i < k; i++ {
				m.Quo(m, p)
			}
			m.Mul(m, big.NewRat(100, 1))
			floor := new(big.Int).Quo(m.Num(), m.Denom()).Int64()
			if got := int64(d.MultiplierAfter(k)); got != floor {
				t.Errorf("%s m(%d) = %d, spec gives %d", d, k, got, floor)
			}
		}
	}
}

func TestPayoutFloors(t *testing.T) {
	cases := []struct {
		bet  string
		m    Multiplier
		want string
	}{
		{"10.00", 194, "19.40"},
		{"0.10", 129, "0.12"}, // 0.129 floors to 0.12
		{"0.15", 145, "0.21"}, // 0.2175
		{"1000.00", 99328, "993280.00"},
		{"12.34", 1722, "212.49"}, // 212.4948
	}
	for _, c := range cases {
		if got := Payout(money.MustParse(c.bet), c.m).String(); got != c.want {
			t.Errorf("Payout(%s, %s) = %s, want %s", c.bet, c.m, got, c.want)
		}
	}
}

func TestValidation(t *testing.T) {
	if _, err := ParseDifficulty("easy"); !errors.Is(err, ErrInvalidDifficulty) {
		t.Errorf("lowercase difficulty accepted: %v", err)
	}
	for _, bet := range []money.Money{MinBet - 1, MaxBet + 1, 0} {
		if _, err := NewRound(Easy, bet); !errors.Is(err, ErrInvalidBet) {
			t.Errorf("bet %s accepted: %v", bet, err)
		}
	}
	for _, bet := range []money.Money{MinBet, MaxBet} {
		if _, err := NewRound(Easy, bet); err != nil {
			t.Errorf("bet %s rejected: %v", bet, err)
		}
	}
}

func TestRoundLifecycle(t *testing.T) {
	t.Run("safe pick then cash out", func(t *testing.T) {
		r, _ := NewRound(Hard, money.MustParse("10.00"))
		if err := r.CashOut(); !errors.Is(err, ErrNothingToCashOut) {
			t.Fatalf("cash out at level 0: %v", err)
		}
		if err := r.Pick(0, 1); err != nil {
			t.Fatal(err)
		}
		if r.Level != 1 || r.Status != Active || r.Payout().String() != "19.40" {
			t.Fatalf("after safe pick: %+v payout %s", r, r.Payout())
		}
		if err := r.CashOut(); err != nil {
			t.Fatal(err)
		}
		if r.Status != CashedOut || r.Payout().String() != "19.40" {
			t.Fatalf("after cash out: %+v payout %s", r, r.Payout())
		}
		if err := r.Pick(0, 1); !errors.Is(err, ErrRoundNotActive) {
			t.Fatalf("pick after cash out: %v", err)
		}
		if err := r.CashOut(); !errors.Is(err, ErrRoundNotActive) {
			t.Fatalf("second cash out: %v", err)
		}
	})

	t.Run("trap loses the bet", func(t *testing.T) {
		r, _ := NewRound(Easy, money.MustParse("5.00"))
		_ = r.Pick(1, 0)
		if err := r.Pick(2, 2); err != nil {
			t.Fatal(err)
		}
		if r.Status != Lost || r.Level != 1 || r.Payout() != 0 {
			t.Fatalf("after trap: %+v payout %s", r, r.Payout())
		}
		if err := r.CashOut(); !errors.Is(err, ErrRoundNotActive) {
			t.Fatalf("cash out after loss: %v", err)
		}
	})

	t.Run("tenth level cashes out automatically", func(t *testing.T) {
		r, _ := NewRound(Medium, money.MustParse("1.00"))
		for i := 0; i < Levels; i++ {
			if err := r.Pick(0, 2); err != nil {
				t.Fatalf("pick %d: %v", i, err)
			}
		}
		if r.Status != CashedOut || r.Level != Levels || r.Payout().String() != "55.93" {
			t.Fatalf("after level 10: %+v payout %s", r, r.Payout())
		}
	})

	t.Run("tile bounds", func(t *testing.T) {
		r, _ := NewRound(Hard, money.MustParse("1.00"))
		for _, tile := range []int{-1, 2} {
			if err := r.Pick(tile, 0); !errors.Is(err, ErrInvalidTile) {
				t.Errorf("tile %d: %v", tile, err)
			}
		}
		if r.Level != 0 || r.Status != Active {
			t.Fatalf("invalid pick changed state: %+v", r)
		}
	})
}
