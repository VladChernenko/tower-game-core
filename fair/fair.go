// Package fair implements the provably fair trap derivation from the spec.
package fair

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"

	"github.com/VladChernenko/tower-game-core/game"
)

var (
	ErrInvalidServerSeed = errors.New("fair: server seed must be 64 lowercase hex chars")
	ErrInvalidClientSeed = errors.New("fair: client seed must match ^[A-Za-z0-9_-]{1,64}$")
)

var (
	serverSeedRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
	clientSeedRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// NewServerSeed returns 32 bytes from crypto/rand, hex-encoded.
func NewServerSeed() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("fair: generate server seed: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// HashServerSeed returns hex(SHA-256(seed)), hashing the seed as its ASCII hex string.
func HashServerSeed(serverSeed string) string {
	sum := sha256.Sum256([]byte(serverSeed))
	return hex.EncodeToString(sum[:])
}

func ValidateServerSeed(s string) error {
	if !serverSeedRe.MatchString(s) {
		return ErrInvalidServerSeed
	}
	return nil
}

func ValidateClientSeed(s string) error {
	if !clientSeedRe.MatchString(s) {
		return ErrInvalidClientSeed
	}
	return nil
}

// Trap returns the 0-based trap tile for a 0-based level with the given tile count.
func Trap(serverSeed, clientSeed string, level, tiles int) int {
	for j := 0; ; j++ {
		mac := hmac.New(sha256.New, []byte(serverSeed))
		fmt.Fprintf(mac, "%s:%d:%d", clientSeed, level, j)
		if trap, ok := pickFromDigest(mac.Sum(nil), tiles); ok {
			return trap
		}
	}
}

// pickFromDigest applies rejection sampling to the 8 big-endian uint32 chunks
// of a digest so that every tile is equally likely.
func pickFromDigest(digest []byte, tiles int) (int, bool) {
	n := uint64(tiles)
	limit := (1 << 32) - (1<<32)%n // 2^32 does not fit in uint32
	for i := 0; i+4 <= len(digest); i += 4 {
		x := uint64(binary.BigEndian.Uint32(digest[i:]))
		if x < limit {
			return int(x % n), true
		}
	}
	return 0, false
}

// Traps returns the trap positions of all levels of a round.
func Traps(serverSeed, clientSeed string, d game.Difficulty) [game.Levels]int {
	var traps [game.Levels]int
	for level := range traps {
		traps[level] = Trap(serverSeed, clientSeed, level, d.Tiles())
	}
	return traps
}
