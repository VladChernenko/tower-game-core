# Notes

## 1. How rules 1–4 are guaranteed

Every money step is written to PostgreSQL before the wallet is called. Wallet
calls use stable IDs derived from the round (`debit:<roundID>`,
`credit:<roundID>`). No database lock is held during a wallet call. Every state
change is a compare-and-swap:
`UPDATE rounds … WHERE status = $old AND level = $old`.

**Rule 1 (idempotent start).** `round_idempotency` is a regular table with
`PRIMARY KEY (player_id, idempotency_key)`. It is written in the same
transaction as the round. A concurrent duplicate blocks on the unique index
and then reads the existing round. A retry reuses the same debit ID, so the
wallet debits once. The table is not partitioned, so this also holds when the
retry comes on another day.

**Rule 2 (one active round).** `active_rounds` has `PRIMARY KEY (player_id)`
and is written in the same transaction as the round. The row is deleted only
by the transition to a final status. A round that still waits for its debit or
its payout keeps the slot, so a player cannot start a new round while money of
the old one is unsettled.

**Rule 3 (concurrent Pick/CashOut).** All callers read the same
`(status, level)`. Only one compare-and-swap succeeds, and the others get
`ErrConcurrentAction`. A payout requires the single `ACTIVE → PENDING_CREDIT`
transition and uses one credit ID per round, so it cannot be paid twice.

**Rule 4 (wallet timeouts).**
- A debit with an unknown outcome is retried up to 3 times with the same ID.
  If it is still unknown, the round is stored as `CANCELLING` and then rolled
  back.
- The wallet refuses a `Debit` whose ID was already rolled back. A delayed
  debit therefore cannot take money after the refund.
- A credit is never cancelled, only retried. `PENDING_CREDIT` stays in the
  database until `CashOut` or `Recover` pays it.
- All of this is tested with the fake wallet applying the operation and then
  returning a timeout.

## 2. Partitions

The partition key is `created_at`, the round start time (UTC, one partition per
day). A round never moves between partitions. `PRIMARY KEY (id, created_at)`
is local to each partition. That is why rules 1 and 2 live in the two regular
tables.

**Creating partitions.** A job runs every few hours. It is idempotent and keeps
7 days of future partitions. I would not use `CREATE TABLE … PARTITION OF`,
because it takes `ACCESS EXCLUSIVE` on the parent, which stops all traffic and
queues every query behind it while it waits. Instead:
1. `CREATE TABLE rounds_YYYYMMDD (LIKE rounds INCLUDING ALL)`.
2. Add a `CHECK` that matches the bounds.
3. `ALTER TABLE rounds ATTACH PARTITION … FOR VALUES FROM … TO …`. This takes
   only `SHARE UPDATE EXCLUSIVE` on the parent, so reads and writes continue,
   and the `CHECK` lets it skip the validation scan.
4. Drop the `CHECK`.

Every DDL statement runs with a short `lock_timeout` and a retry.

**Dropping partitions.** After 90 days the job runs
`ALTER TABLE rounds DETACH PARTITION … CONCURRENTLY` and then `DROP TABLE`.
`DETACH … CONCURRENTLY` takes `SHARE UPDATE EXCLUSIVE` and cannot run in a
transaction block. If it is interrupted, `DETACH … FINALIZE` completes it.
Before dropping, the job checks that `active_rounds` has nothing in that day.
Old `round_idempotency` rows are deleted in batches.

**If the job did not run for a few days.** The 7-day buffer keeps inserts
working, and the next run creates what is missing and drops everything
expired. If the buffer runs out, the INSERT fails inside the `StartRound`
transaction before any debit (tested), so no money is lost, but rounds cannot
start. An alert fires when fewer than 3 future partitions exist.

**No default partition.** Rows in it would make attaching that day later
require a scan and a strong lock, and `DETACH CONCURRENTLY` is not allowed
while a default partition exists. I prefer a loud failure plus monitoring.

## 3. Crash right after a successful Debit

Before the debit, the round was committed as `PENDING_DEBIT` together with its
idempotency key and the player's active slot, so the debit ID is known after
the restart. Two paths complete it:
- **The player retries** `StartRound` with the same key. The service repeats
  the idempotent debit, gets success and the round becomes `ACTIVE`.
- **`Recover(olderThan)` runs periodically.** It finds rounds that have been
  pending for longer than `olderThan` through `active_rounds`, marks them
  `CANCELLING`, rolls back the debit and frees the slot. Stuck payouts
  (`PENDING_CREDIT`) are credited the same way.

`Recover` is implemented and tested (`TestCrashAfterDebit`,
`TestCrashBeforeCredit`); scheduling it is not. Its threshold must exceed the
longest request. Even if recovery and a live request overlap, the
compare-and-swap and the wallet refusing a rolled-back debit keep it safe.

## 4. Player history at 1.8 billion rows

Index (created on the parent, physically one per partition):
`(player_id, created_at DESC, id DESC)`. Keyset pagination, where the cursor is
the last `(created_at, id)` of the previous page:

```sql
SELECT id, created_at, status, difficulty, bet_cents, level, payout_cents
FROM rounds
WHERE player_id = $1
  AND created_at >= now() - interval '90 days'
  AND created_at <= $2                -- lets the planner prune newer partitions
  AND (created_at, id) < ($2, $3)     -- exact cursor; omitted on the first page
ORDER BY created_at DESC, id DESC
LIMIT 50;
```

The sort order matches the partition order. `EXPLAIN` on PostgreSQL 16 shows
that partitions newer than the cursor are pruned and the rest are read as an
`Append` of index scans, newest first, with no `Sort` node. Execution stops
once it has 50 rows. Each page costs a few index range scans and no `OFFSET`. For a player with sparse history, a page
can probe the index of many partitions; each probe is cheap.

## 5. RTP

Exact RTP for "always cash out after k safe levels", with a bet of 1.00 (the
same for any whole-unit bet). It is computed with rational arithmetic in
`game.RTP`.

| k | EASY | MEDIUM | HARD |
|---|---|---|---|
| 1 | 96.7500% | 96.6667% | 97.0000% |
| 2 | 96.7500% | 96.8889% | 97.0000% |
| 3 | 96.6094% | 96.8889% | 97.0000% |
| 4 | 96.8203% | 96.9877% | 97.0000% |
| 5 | 96.8203% | 96.9218% | 97.0000% |
| 6 | 96.9983% | 96.9218% | 97.0000% |
| 7 | 96.9093% | 96.9803% | 97.0000% |
| 8 | 96.9093% | 96.9998% | 97.0000% |
| 9 | 96.9343% | 96.9998% | 97.0000% |
| 10 | 96.9719% | 96.9912% | 97.0000% |

Without rounding, RTP would be pᵏ · 0.97 / pᵏ = 97% for every k. The
difference comes only from flooring:
- **HARD:** `0.97 / 0.5ᵏ = 0.97 · 2ᵏ` has at most two decimals, so nothing is
  lost.
- **EASY and MEDIUM:** `(4/3)ᵏ` and `(3/2)ᵏ` are not, and the floor to 2
  decimals always lowers RTP.
- **Small bets:** the payout is floored to cents a second time, so small bets
  lose more. For example, bet 0.10 on EASY with k=1 pays 0.12 instead of
  0.129, which gives an RTP of 90%.

**Monte Carlo** (`TestMonteCarloRTP`) plays 200,000 rounds per case through the
real engine and trap derivation: EASY k=1, MEDIUM k=3, HARD k=2. The player
always picks tile 0, because a random pick survives with (n−1)/n even if the
traps are biased.
- **Tolerance: 5 standard errors.** One round returns R = payout/bet with
  probability q = pᵏ and 0 otherwise, so SE = R·√(q(1−q)/N), which is
  ±0.6 to ±1.9 percentage points here.
- **It cannot fail randomly.** With random seeds a correct game would fail
  with probability below 10⁻⁶, and the seeds come from a fixed PRNG, so the
  test is deterministic.
- **It does fail for a broken game.** A swapped trap/safe tile, a wrong level
  index or a constant trap moves RTP by tens of points.

## 6. AI

I used ChatGPT to analyse the task and design the solution, and Cursor
(Claude) to write the code.

1. **A false bug report about the test vectors.** In the design phase ChatGPT
   flagged the first README test vector: it claimed the server seed did not
   look like 64 hex characters and suggested the vectors might be
   inconsistent. Before writing code around it, I had the length checked and
   the README algorithm run independently. The seed is exactly 64 characters,
   and all three vectors, hashes included, are reproduced. No workaround was
   needed.
2. **Delayed duplicate picks were accepted as new moves.** The proposed
   concurrency design only protected against picks that overlap in time. A
   duplicate click that arrives after the first one has committed passes the
   check, and the player climbs two levels with one click. The AI presented
   this as an unavoidable limitation. I pointed out that a pick should be
   bound to the level it was made on, so that a late request for step 3 is
   rejected once the round is at step 4. `Pick` from the README has no such
   parameter, so I kept the required signature. The compare-and-swap already
   checks the level, so adding `expectedLevel` to `Pick` is a small change
   (see section 7).

## 7. Skipped or simplified

- **Level-bound picks.** `Pick` has no `expectedLevel` or request ID, so a
  duplicate arriving after the first pick completed counts as a new move. The
  fix is to pass it into the existing compare-and-swap.
- **Partition maintenance job** (section 2) and a scheduler for `Recover`.
- **Cleanup of `round_idempotency`.** Production would use a TTL with batched
  deletes, or daily partitions with a documented dedup window.
- **Abandoned `ACTIVE` rounds** keep the player's slot until the player returns;
  a forfeit or auto-cash-out policy is a product decision.
- **Server seeds** are stored in plain text; production would encrypt them at
  rest.
- **Money** is `int64` cents rather than a decimal library: one currency, two
  decimals, small range.

### Assumptions

- **Bets** are strings with exactly two decimals (`"12.50"`).
- **The same idempotency key with other parameters** returns
  `ErrIdempotencyMismatch`.
- **After insufficient funds,** a retry with the same key replays the error.
- **The server seed and traps** are revealed for every final status,
  including cancelled rounds.
- **Reusing a wallet txID** with a different operation, player or amount is an
  error.
