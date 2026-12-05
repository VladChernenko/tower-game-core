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
flowchart TD
    CLI["cmd/verify<br/>trap verifier CLI"] --> FAIR
    GAME["game<br/>rules, multipliers, payouts"] --> MONEY["money<br/>amounts in integer cents"]
    FAIR["fair<br/>seeds, hash, trap derivation"] --> GAME

    SVC["service (planned)<br/>StartRound / Pick / CashOut"] -.-> GAME
    SVC -.-> FAIR
    WALLET["wallet<br/>interface + in-memory fake"] --> MONEY
    SVC -.-> WALLET
    SVC -.-> PG[("PostgreSQL 15+ (planned)<br/>daily partitions")]
```

Solid arrows are implemented, dashed ones are planned.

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
