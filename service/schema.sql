-- Rounds are partitioned by day on created_at. A unique constraint on a
-- partitioned table must include the partition key, so PRIMARY KEY (id) or
-- UNIQUE (player_id, idempotency_key) are impossible here. Global uniqueness
-- for rules 1 and 2 lives in the two small regular tables below.
CREATE TABLE IF NOT EXISTS rounds (
    id               uuid        NOT NULL,
    created_at       timestamptz NOT NULL,
    player_id        text        NOT NULL,
    idempotency_key  text        NOT NULL,
    status           text        NOT NULL CHECK (status IN (
        'PENDING_DEBIT', 'ACTIVE', 'PENDING_CREDIT', 'CANCELLING',
        'LOST', 'CASHED_OUT', 'REJECTED', 'CANCELLED')),
    difficulty       text        NOT NULL,
    bet_cents        bigint      NOT NULL CHECK (bet_cents BETWEEN 10 AND 100000),
    client_seed      text        NOT NULL,
    server_seed      text        NOT NULL,
    server_seed_hash text        NOT NULL,
    level            smallint    NOT NULL CHECK (level BETWEEN 0 AND 10),
    payout_cents     bigint      NOT NULL CHECK (payout_cents >= 0),
    updated_at       timestamptz NOT NULL,
    PRIMARY KEY (id, created_at)
) PARTITION BY RANGE (created_at);

-- Player history: WHERE player_id = $1 ORDER BY created_at DESC, id DESC.
CREATE INDEX IF NOT EXISTS rounds_player_history_idx ON rounds (player_id, created_at DESC, id DESC);

-- Rule 1: one round per (player, idempotency key), whatever day it was created.
CREATE TABLE IF NOT EXISTS round_idempotency (
    player_id        text        NOT NULL,
    idempotency_key  text        NOT NULL,
    round_id         uuid        NOT NULL,
    round_created_at timestamptz NOT NULL,
    PRIMARY KEY (player_id, idempotency_key)
);

-- Rule 2: at most one unfinished round per player. The row lives from
-- StartRound until the round reaches a final status, including pending
-- debit/credit states, so it also lists everything recovery has to look at.
CREATE TABLE IF NOT EXISTS active_rounds (
    player_id        text        PRIMARY KEY,
    round_id         uuid        NOT NULL,
    round_created_at timestamptz NOT NULL
);
