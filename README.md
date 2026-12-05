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

Packages and what they provide:

```mermaid
%%{init: {"flowchart": {"htmlLabels": false}}}%%
flowchart TB
    subgraph CLI["cmd/verify"]
        V["prints traps of a round"]
    end

    subgraph FAIR["fair"]
        F1["NewServerSeed"]
        F2["HashServerSeed (SHA-256)"]
        F3["Traps (HMAC-SHA256)"]
    end

    subgraph GAME["game"]
        G1["EASY / MEDIUM / HARD"]
        G2["MultiplierAfter, Payout"]
        G3["Round: Pick, CashOut"]
    end

    subgraph WALLET["wallet"]
        W1["Wallet interface"]
        W2["Fake: idempotent by txID"]
        W3["FailNext: injected timeouts"]
    end

    subgraph MONEY["money"]
        M1["Money in integer cents"]
    end

    CLI --> FAIR --> GAME --> MONEY
    WALLET --> MONEY
```

How a round uses them:

```mermaid
%%{init: {"flowchart": {"htmlLabels": false}}}%%
flowchart LR
    P(["Player"]) --> S["service"]
    S -->|"seeds, traps"| FAIR["fair"]
    S -->|"rules, payout"| GAME["game"]
    S -->|"debit, credit"| WALLET["wallet"]
    S -->|"rounds"| PG[("PostgreSQL")]
```

Round lifecycle. Every state is stored before the wallet is called, so a
timeout or a crash always leaves a round that says what to do next:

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

## Packages

| Package | Purpose |
|---|---|
| `money` | `Money` as `int64` cents; strict parsing of `"12.50"` strings. No floats. |
| `game` | Difficulties, bet limits, exact integer multipliers, payouts, pure round state machine, exact RTP. |
| `fair` | Server seed generation, SHA-256 commitment, HMAC-SHA256 trap derivation with rejection sampling. |
| `wallet` | External wallet interface and a thread-safe in-memory fake with fault injection (timeouts before or after applying an operation). |
| `service` | `StartRound`, `Pick`, `CashOut` and `Recover` on PostgreSQL with daily partitions. |
| `cmd/verify` | Prints the trap positions of a round so anyone can verify it. |

## Usage

Run all tests with the race detector. Integration tests start PostgreSQL 16
in Docker via Testcontainers, so Docker must be running:

```sh
make test   # go test -race ./...
```

To use an existing database instead, set
`TEST_DATABASE_URL=postgres://user:pass@localhost:5432/db?sslmode=disable`.

Verify a finished round:

```sh
go run ./cmd/verify --server-seed <hex> --client-seed <s> --difficulty EASY
# [2,1,1,3,2,1,0,0,2,1]
```

Requires Go 1.26+ and Docker.
