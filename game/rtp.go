package game

import (
	"math/big"

	"github.com/VladChernenko/tower-game-core/money"
)

// RTP returns the exact return to player for the strategy "always cash out
// after k safe levels" with the given bet: p^k × payout(bet, m(k)) / bet.
// It is below 0.97 when flooring the multiplier or the payout loses value.
func RTP(d Difficulty, k int, bet money.Money) *big.Rat {
	n := int64(d.Tiles())
	rtp := big.NewRat(int64(Payout(bet, d.MultiplierAfter(k))), int64(bet))
	for i := 0; i < k; i++ {
		rtp.Mul(rtp, big.NewRat(n-1, n))
	}
	return rtp
}
