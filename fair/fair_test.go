package fair

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/VladChernenko/tower-game-core/game"
)

func TestSpecVectors(t *testing.T) {
	vectors := []struct {
		serverSeed, clientSeed string
		difficulty             game.Difficulty
		hash                   string
		traps                  [game.Levels]int
	}{
		{
			"a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01", "player-seed-1", game.Easy,
			"b5512ce98870ccda63ee4717e7971959167017290d9c5efe05c6f7057b996a3c",
			[game.Levels]int{2, 1, 1, 3, 2, 1, 0, 0, 2, 1},
		},
		{
			"a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01", "player-seed-1", game.Hard,
			"b5512ce98870ccda63ee4717e7971959167017290d9c5efe05c6f7057b996a3c",
			[game.Levels]int{0, 1, 1, 1, 0, 1, 0, 0, 0, 1},
		},
		{
			"0000000000000000000000000000000000000000000000000000000000000000", "x", game.Medium,
			"60e05bd1b195af2f94112fa7197a5c88289058840ce7c6df9693756bc6250f55",
			[game.Levels]int{0, 2, 1, 1, 0, 2, 2, 1, 2, 1},
		},
	}
	for _, v := range vectors {
		if err := ValidateServerSeed(v.serverSeed); err != nil {
			t.Errorf("vector seed rejected: %v", err)
		}
		if got := HashServerSeed(v.serverSeed); got != v.hash {
			t.Errorf("hash = %s, want %s", got, v.hash)
		}
		if got := Traps(v.serverSeed, v.clientSeed, v.difficulty); got != v.traps {
			t.Errorf("%s traps = %v, want %v", v.difficulty, got, v.traps)
		}
	}
}

func TestPickFromDigestRejectsBiasedValues(t *testing.T) {
	// For 3 tiles the limit is 2^32 - 1, so 0xFFFFFFFF must be skipped.
	digest := make([]byte, 32)
	copy(digest, []byte{0xFF, 0xFF, 0xFF, 0xFF, 0x00, 0x00, 0x00, 0x05})
	if got, ok := pickFromDigest(digest, 3); !ok || got != 5%3 {
		t.Fatalf("got %d, %v; want %d from the second chunk", got, ok, 5%3)
	}

	allRejected := bytes.Repeat([]byte{0xFF}, 32)
	if _, ok := pickFromDigest(allRejected, 3); ok {
		t.Fatal("expected no value when every chunk is rejected")
	}
	// Powers of two never reject: the limit is exactly 2^32.
	if got, ok := pickFromDigest(allRejected, 4); !ok || got != 3 {
		t.Fatalf("4 tiles: got %d, %v", got, ok)
	}
}

func TestNewServerSeed(t *testing.T) {
	a, err := NewServerSeed()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := NewServerSeed()
	if ValidateServerSeed(a) != nil || ValidateServerSeed(b) != nil {
		t.Fatalf("invalid seeds: %q %q", a, b)
	}
	if a == b {
		t.Fatal("two generated seeds are equal")
	}
}

func TestValidateClientSeed(t *testing.T) {
	for _, s := range []string{"x", "player-seed-1", "A_b-9", strings.Repeat("a", 64)} {
		if err := ValidateClientSeed(s); err != nil {
			t.Errorf("%q rejected: %v", s, err)
		}
	}
	for _, s := range []string{"", "a b", "a:b", "é", "a\n", strings.Repeat("a", 65)} {
		if err := ValidateClientSeed(s); !errors.Is(err, ErrInvalidClientSeed) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestValidateServerSeed(t *testing.T) {
	for _, s := range []string{"", strings.Repeat("a", 63), strings.Repeat("A", 64), strings.Repeat("g", 64)} {
		if err := ValidateServerSeed(s); !errors.Is(err, ErrInvalidServerSeed) {
			t.Errorf("%q accepted", s)
		}
	}
}
