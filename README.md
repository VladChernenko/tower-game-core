# tower-game-core

Core of the **Tower** game as a Go library: a provably fair multi-step game,
money moving through an external wallet, and rounds stored in a
time-partitioned PostgreSQL table. No HTTP, no UI.

The player bets and climbs a 10-level tower. Each level has one trap among
4 / 3 / 2 tiles (`EASY` / `MEDIUM` / `HARD`). A safe tile raises the multiplier,
the trap loses the bet, the player may cash out after at least one safe level,
and clearing level 10 cashes out automatically.

## Architecture

```mermaid
flowchart TD
    CLI["cmd/verify<br/>trap verifier CLI"] --> FAIR
    GAME["game<br/>rules, multipliers, payouts"] --> MONEY["money<br/>amounts in integer cents"]
    FAIR["fair<br/>seeds, hash, trap derivation"] --> GAME

    SVC["service (planned)<br/>StartRound / Pick / CashOut"] -.-> GAME
    SVC -.-> FAIR
    SVC -.-> WALLET["wallet (planned)<br/>interface + in-memory fake"]
    SVC -.-> PG[("PostgreSQL 15+ (planned)<br/>daily partitions")]
```

Solid arrows are implemented, dashed ones are planned.

## Packages

| Package | Purpose |
|---|---|
| `money` | `Money` as `int64` cents; strict parsing of `"12.50"` strings. No floats. |
| `game` | Difficulties, bet limits, exact integer multipliers, payouts, pure round state machine. |
| `fair` | Server seed generation, SHA-256 commitment, HMAC-SHA256 trap derivation with rejection sampling. |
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
