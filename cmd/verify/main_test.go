package main

import (
	"bytes"
	"io"
	"testing"
)

const specSeed = "a3f1c2e4b5d6978812345678abcdef0123456789abcdef0123456789abcdef01"

func TestRunPrintsTraps(t *testing.T) {
	var out bytes.Buffer
	args := []string{"--server-seed", specSeed, "--client-seed", "player-seed-1", "--difficulty", "EASY"}
	if err := run(args, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "[2,1,1,3,2,1,0,0,2,1]\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}
}

func TestRunRejectsInvalidInput(t *testing.T) {
	cases := [][]string{
		{"--server-seed", "abc", "--client-seed", "x", "--difficulty", "EASY"},
		{"--server-seed", specSeed, "--client-seed", "bad seed", "--difficulty", "EASY"},
		{"--server-seed", specSeed, "--client-seed", "x", "--difficulty", "IMPOSSIBLE"},
		{"--unknown-flag"},
	}
	for _, args := range cases {
		if err := run(args, io.Discard, io.Discard); err == nil {
			t.Errorf("run(%v) succeeded", args)
		}
	}
}
