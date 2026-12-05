package service

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/VladChernenko/tower-game-core/game"
	"github.com/VladChernenko/tower-game-core/money"
)

//go:embed schema.sql
var schema string

// Migrate creates the tables if they do not exist.
func Migrate(ctx context.Context, db *pgxpool.Pool) error {
	_, err := db.Exec(ctx, schema)
	return err
}

// EnsurePartitions creates the daily (UTC) partitions covering [from, to].
// Production would run this from a scheduled job ahead of time; see NOTES.md.
func EnsurePartitions(ctx context.Context, db *pgxpool.Pool, from, to time.Time) error {
	day := from.UTC().Truncate(24 * time.Hour)
	for ; !day.After(to); day = day.AddDate(0, 0, 1) {
		next := day.AddDate(0, 0, 1)
		sql := fmt.Sprintf(`CREATE TABLE IF NOT EXISTS rounds_%s PARTITION OF rounds FOR VALUES FROM ('%s') TO ('%s')`,
			day.Format("20060102"), day.Format(time.RFC3339), next.Format(time.RFC3339))
		if _, err := db.Exec(ctx, sql); err != nil {
			return fmt.Errorf("create partition for %s: %w", day.Format(time.DateOnly), err)
		}
	}
	return nil
}

// record is a full row of the rounds table, including secrets.
type record struct {
	ID             string
	CreatedAt      time.Time
	PlayerID       string
	IdempotencyKey string
	Status         Status
	Difficulty     game.Difficulty
	Bet            money.Money
	ClientSeed     string
	ServerSeed     string
	ServerSeedHash string
	Level          int
	Payout         money.Money
}

func (r record) with(s Status) record {
	r.Status = s
	return r
}

const columns = `id, created_at, player_id, idempotency_key, status, difficulty, bet_cents,
	client_seed, server_seed, server_seed_hash, level, payout_cents`

func scanRecord(row pgx.Row) (record, error) {
	var r record
	err := row.Scan(&r.ID, &r.CreatedAt, &r.PlayerID, &r.IdempotencyKey, &r.Status, &r.Difficulty, &r.Bet,
		&r.ClientSeed, &r.ServerSeed, &r.ServerSeedHash, &r.Level, &r.Payout)
	return r, err
}

var errStale = errors.New("round changed concurrently")

// createRound atomically reserves the idempotency key and the player's active
// slot and inserts the round. If the key is already taken it returns the
// existing round with created == false.
func (s *Service) createRound(ctx context.Context, r record) (_ record, created bool, err error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return record{}, false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	// A concurrent insert of the same key blocks here until the other
	// transaction finishes, then either conflicts or proceeds.
	tag, err := tx.Exec(ctx, `
		INSERT INTO round_idempotency (player_id, idempotency_key, round_id, round_created_at)
		VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING`,
		r.PlayerID, r.IdempotencyKey, r.ID, r.CreatedAt)
	if err != nil {
		return record{}, false, err
	}
	if tag.RowsAffected() == 0 {
		var id string
		var createdAt time.Time
		err := tx.QueryRow(ctx, `
			SELECT round_id, round_created_at FROM round_idempotency
			WHERE player_id = $1 AND idempotency_key = $2`,
			r.PlayerID, r.IdempotencyKey).Scan(&id, &createdAt)
		if err != nil {
			return record{}, false, err
		}
		existing, err := getRound(ctx, tx, id, createdAt)
		return existing, false, err
	}

	tag, err = tx.Exec(ctx, `
		INSERT INTO active_rounds (player_id, round_id, round_created_at)
		VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`,
		r.PlayerID, r.ID, r.CreatedAt)
	if err != nil {
		return record{}, false, err
	}
	if tag.RowsAffected() == 0 {
		return record{}, false, ErrActiveRoundExists
	}

	// Fails without a partition for created_at, before any money moves.
	_, err = tx.Exec(ctx, `INSERT INTO rounds (`+columns+`, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $2)`,
		r.ID, r.CreatedAt, r.PlayerID, r.IdempotencyKey, r.Status, r.Difficulty, r.Bet,
		r.ClientSeed, r.ServerSeed, r.ServerSeedHash, r.Level, r.Payout)
	if err != nil {
		return record{}, false, err
	}
	return r, true, tx.Commit(ctx)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// getRound loads a round by its full primary key, so only one partition is read.
func getRound(ctx context.Context, q querier, id string, createdAt time.Time) (record, error) {
	return scanRecord(q.QueryRow(ctx,
		`SELECT `+columns+` FROM rounds WHERE id = $1 AND created_at = $2`, id, createdAt))
}

// activeRound loads the player's unfinished round if it is roundID.
// Looking it up through the player's slot also checks ownership.
func (s *Service) activeRound(ctx context.Context, playerID, roundID string) (record, error) {
	var id string
	var createdAt time.Time
	err := s.db.QueryRow(ctx,
		`SELECT round_id, round_created_at FROM active_rounds WHERE player_id = $1`,
		playerID).Scan(&id, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && id != roundID) {
		return record{}, ErrRoundNotActive
	}
	if err != nil {
		return record{}, err
	}
	return getRound(ctx, s.db, id, createdAt)
}

// transition moves a round from state `from` to state `to` only if the stored
// status and level still match `from` (compare-and-swap). It returns errStale
// otherwise. Reaching a final status frees the player's active slot.
func (s *Service) transition(ctx context.Context, from, to record) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	tag, err := tx.Exec(ctx, `
		UPDATE rounds SET status = $1, level = $2, payout_cents = $3, updated_at = $4
		WHERE id = $5 AND created_at = $6 AND status = $7 AND level = $8`,
		to.Status, to.Level, to.Payout, s.now().UTC(), from.ID, from.CreatedAt, from.Status, from.Level)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errStale
	}
	if to.Status.Finished() {
		if _, err := tx.Exec(ctx, `DELETE FROM active_rounds WHERE player_id = $1 AND round_id = $2`,
			from.PlayerID, from.ID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// stuckRounds lists unfinished rounds in a pending money state not updated since before.
func (s *Service) stuckRounds(ctx context.Context, before time.Time) ([]record, error) {
	rows, err := s.db.Query(ctx, `
		SELECT a.round_id, a.round_created_at
		FROM active_rounds a
		JOIN rounds r ON r.id = a.round_id AND r.created_at = a.round_created_at
		WHERE r.status IN ('PENDING_DEBIT', 'CANCELLING', 'PENDING_CREDIT') AND r.updated_at <= $1`,
		before)
	if err != nil {
		return nil, err
	}
	type key struct {
		id        string
		createdAt time.Time
	}
	keys, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (key, error) {
		var k key
		return k, row.Scan(&k.id, &k.createdAt)
	})
	if err != nil {
		return nil, err
	}
	recs := make([]record, 0, len(keys))
	for _, k := range keys {
		r, err := getRound(ctx, s.db, k.id, k.createdAt)
		if err != nil {
			return nil, err
		}
		recs = append(recs, r)
	}
	return recs, nil
}
