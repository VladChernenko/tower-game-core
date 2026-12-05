package service

import (
	"context"
	"log"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/VladChernenko/tower-game-core/fair"
	"github.com/VladChernenko/tower-game-core/game"
	"github.com/VladChernenko/tower-game-core/money"
	"github.com/VladChernenko/tower-game-core/wallet"
)

var testDB *pgxpool.Pool

// TestMain starts PostgreSQL in Docker via Testcontainers, or uses
// TEST_DATABASE_URL if it is set.
func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	ctx := context.Background()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		c, err := postgres.Run(ctx, "postgres:16-alpine",
			postgres.WithDatabase("tower"), postgres.WithUsername("tower"), postgres.WithPassword("tower"),
			postgres.BasicWaitStrategies())
		if err != nil {
			log.Printf("start postgres container (is Docker running?): %v", err)
			return 1
		}
		defer testcontainers.TerminateContainer(c) //nolint:errcheck
		if dsn, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
			log.Print(err)
			return 1
		}
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		log.Print(err)
		return 1
	}
	cfg.MaxConns = 32
	if testDB, err = pgxpool.NewWithConfig(ctx, cfg); err != nil {
		log.Print(err)
		return 1
	}
	defer testDB.Close()

	now := time.Now()
	if err := Migrate(ctx, testDB); err != nil {
		log.Printf("migrate: %v", err)
		return 1
	}
	if err := EnsurePartitions(ctx, testDB, now.AddDate(0, 0, -3), now.AddDate(0, 0, 3)); err != nil {
		log.Printf("partitions: %v", err)
		return 1
	}
	return m.Run()
}

var ctx = context.Background()

type env struct {
	svc    *Service
	wallet *wallet.Fake
	player string
}

// newEnv returns a service with a fresh fake wallet and a unique player holding balance.
func newEnv(t *testing.T, balance string) env {
	t.Helper()
	w := wallet.NewFake()
	svc := New(testDB, w)
	svc.retryDelay = time.Millisecond
	player := "player-" + uuid.NewString()
	w.Deposit(player, money.MustParse(balance))
	return env{svc: svc, wallet: w, player: player}
}

func (e env) balance() string { return e.wallet.Balance(e.player).String() }

func (e env) wantBalance(t *testing.T, want string) {
	t.Helper()
	if got := e.balance(); got != want {
		t.Fatalf("balance = %s, want %s", got, want)
	}
}

func (e env) start(t *testing.T, key, bet string, d game.Difficulty) Round {
	t.Helper()
	r, err := e.svc.StartRound(ctx, e.player, key, money.MustParse(bet), d, "client-seed")
	if err != nil {
		t.Fatalf("StartRound: %v", err)
	}
	return r
}

// traps reads the secret trap positions of a round straight from the database.
func traps(t *testing.T, r Round) [game.Levels]int {
	t.Helper()
	rec, err := getRound(ctx, testDB, r.ID, r.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	return fair.Traps(rec.ServerSeed, rec.ClientSeed, rec.Difficulty)
}

func safeTile(trap int) int { return (trap + 1) % 2 }

func dbStatus(t *testing.T, r Round) Status {
	t.Helper()
	rec, err := getRound(ctx, testDB, r.ID, r.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
	return rec.Status
}
