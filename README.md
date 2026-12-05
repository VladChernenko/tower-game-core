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

How a round will use them (dashed parts are not implemented yet):

```mermaid
%%{init: {"flowchart": {"htmlLabels": false}}}%%
flowchart LR
    P(["Player"]) -.-> S["service"]
    S -.->|"seeds, traps"| FAIR["fair"]
    S -.->|"rules, payout"| GAME["game"]
    S -.->|"debit, credit"| WALLET["wallet"]
    S -.->|"rounds"| PG[("PostgreSQL")]

    classDef todo stroke-dasharray: 5 5
    class S,PG todo
```

## Packages

| Package | Purpose |
|---|---|
| `money` | `Money` as `int64` cents; strict parsing of `"12.50"` strings. No floats. |
| `game` | Difficulties, bet limits, exact integer multipliers, payouts, pure round state machine. |
| `fair` | Server seed generation, SHA-256 commitment, HMAC-SHA256 trap derivation with rejection sampling. |
| `wallet` | External wallet interface and a thread-safe in-memory fake with fault injection (timeouts before or after applying an operation). |
| `cmd/verify` | Prints the trap positions of a round so anyone can verify it. |

## Usage

Run all tests (with the race detector):

```sh
go test -race ./...
```

Verify a finished round:

```sh
go run ./cmd/verify --server-seed <hex> --client-seed <s> --difficulty EASY
# [2,1,1,3,2,1,0,0,2,1]
```

Requires Go 1.24+.
