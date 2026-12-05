# tower-game-core

Go library implementing the Tower game: the player places a bet and climbs a
10-level tower, picking one tile per level. One tile on each level is a trap.
Every safe pick raises the multiplier, the player can cash out at any point
after the first level, and hitting a trap loses the bet.

| Difficulty | Tiles per level |
|---|---|
| `EASY` | 4 |
| `MEDIUM` | 3 |
| `HARD` | 2 |

Trap positions are provably fair: they are derived from a committed server
seed and a client seed, and can be checked after the round with `cmd/verify`.

## Architecture

```mermaid
%%{init: {"flowchart": {"htmlLabels": false}}}%%
flowchart LR
    P(["Player"]) --> S["service"]
    S -->|"seeds, traps"| FAIR["fair"]
    S -->|"rules, payout"| GAME["game"]
    S -->|"debit, credit"| WALLET["wallet"]
    S -->|"rounds"| PG[("PostgreSQL")]
```

| Package | Purpose |
|---|---|
| `service` | `StartRound`, `Pick`, `CashOut` and `Recover` on PostgreSQL with daily partitions. |
| `game` | Difficulties, bet limits, exact integer multipliers, payouts, pure round state machine, exact RTP. |
| `fair` | Server seed generation, SHA-256 commitment, HMAC-SHA256 trap derivation with rejection sampling. |
| `wallet` | External wallet interface and a thread-safe in-memory fake with fault injection. |
| `money` | `Money` as `int64` cents; strict parsing of `"12.50"` strings. |
| `cmd/verify` | Prints the trap positions of a round so anyone can verify it. |

Every round state is stored before the wallet is called, so a timeout or a
crash always leaves a round that says what to do next:

```mermaid
stateDiagram-v2
    [*] --> PENDING_DEBIT
    PENDING_DEBIT --> ACTIVE: debit ok
    PENDING_DEBIT --> REJECTED: no funds
    PENDING_DEBIT --> CANCELLING: debit unknown
    CANCELLING --> CANCELLED: rollback ok
    ACTIVE --> ACTIVE: safe pick
    ACTIVE --> LOST: trap
    ACTIVE --> PENDING_CREDIT: cash out
    PENDING_CREDIT --> CASHED_OUT: credit ok
```

Design decisions, partition maintenance and the RTP table are in
[NOTES.md](NOTES.md).

## Usage

```go
db, _ := pgxpool.New(ctx, dsn)
_ = service.Migrate(ctx, db)
_ = service.EnsurePartitions(ctx, db, time.Now(), time.Now().AddDate(0, 0, 7))

svc := service.New(db, myWallet) // any wallet.Wallet implementation

round, err := svc.StartRound(ctx, "alice", "request-1", money.MustParse("10.00"), game.Hard, "alice-seed")
round, err = svc.Pick(ctx, "alice", round.ID, 0)
round, err = svc.CashOut(ctx, "alice", round.ID)
```

Verify a finished round:

```sh
go run ./cmd/verify --server-seed <hex> --client-seed <s> --difficulty EASY
# [2,1,1,3,2,1,0,0,2,1]
```

## Tests

Requires Go 1.26+ and Docker. Integration tests start PostgreSQL 16 via
Testcontainers:

```sh
make test   # go test -race ./...
```

To use an existing database instead, set
`TEST_DATABASE_URL=postgres://user:pass@localhost:5432/db?sslmode=disable`.
