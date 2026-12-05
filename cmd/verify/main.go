// Command verify prints the trap positions of a finished round so that a player
// can check them against the revealed server seed and the committed hash.
//
//	go run ./cmd/verify --server-seed <hex> --client-seed <s> --difficulty EASY
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/VladChernenko/tower-game-core/fair"
	"github.com/VladChernenko/tower-game-core/game"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "verify:", err)
		os.Exit(2)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	serverSeed := fs.String("server-seed", "", "revealed server seed (64 lowercase hex chars)")
	clientSeed := fs.String("client-seed", "", "client seed used for the round")
	difficulty := fs.String("difficulty", "", "EASY, MEDIUM or HARD")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if err := fair.ValidateServerSeed(*serverSeed); err != nil {
		return err
	}
	if err := fair.ValidateClientSeed(*clientSeed); err != nil {
		return err
	}
	d, err := game.ParseDifficulty(*difficulty)
	if err != nil {
		return err
	}

	traps := fair.Traps(*serverSeed, *clientSeed, d)
	parts := make([]string, len(traps))
	for i, t := range traps {
		parts[i] = strconv.Itoa(t)
	}
	_, err = fmt.Fprintf(stdout, "[%s]\n", strings.Join(parts, ","))
	return err
}
