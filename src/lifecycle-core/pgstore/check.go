package pgstore

import (
	"context"
	"errors"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// Check hashes the object rows that exist, compares the head with the
// history, checks row revision bounds and rebuilds state at the head.
// It runs read-only and takes no writer lock. A missing store, a changed
// object body, an absent object referenced by a Host state index, an
// inconsistent head or an invalid revision bound gives invalid_store.
// A successful check does not prove that every original object was restored.
func Check(ctx context.Context, pool *pgxpool.Pool, name string) error {
	version, err := schemaVersion(ctx, pool)
	if err != nil {
		return fault(err)
	}
	if version != SchemaVersion {
		return versionFault(version)
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return fault(err)
	}
	defer tx.Rollback(ctx)
	s := &Store{pool: pool}
	var headSeq int64
	var headCursor string
	err = tx.QueryRow(ctx, "SELECT id, uid, head_seq, head_cursor, coalesce(scope_indexed, false) FROM entelos.stores WHERE name = $1", name).
		Scan(&s.id, &s.uid, &headSeq, &headCursor, &s.scopeIndexed)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalid("the store does not exist")
	}
	if err != nil {
		return fault(err)
	}

	// The revisions are 1 to the head, and the head cursor is the cursor of
	// the last one.
	var count, last int64
	var lastCursor string
	if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(max(seq), 0),
		coalesce((SELECT cursor FROM entelos.revisions WHERE store_id = $1 ORDER BY seq DESC LIMIT 1), '')
		FROM entelos.revisions WHERE store_id = $1`, s.id).Scan(&count, &last, &lastCursor); err != nil {
		return fault(err)
	}
	if count != headSeq || last != headSeq || lastCursor != headCursor {
		return invalid("the head is not the last revision of " + strconv.FormatInt(count, 10))
	}

	// No row starts after the head, and no row closes at or before it starts.
	var bad int64
	if err := tx.QueryRow(ctx, `SELECT
		(SELECT count(*) FROM entelos.state WHERE store_id = $1 AND (since > $2 OR until <= since OR until > $2)) +
		(SELECT count(*) FROM entelos.objects WHERE store_id = $1 AND since > $2) +
		(SELECT count(*) FROM entelos.requests WHERE store_id = $1 AND since > $2)`, s.id, headSeq).Scan(&bad); err != nil {
		return fault(err)
	}
	if bad != 0 {
		return invalid(strconv.FormatInt(bad, 10) + " rows have invalid revision bounds")
	}

	rows, err := tx.Query(ctx, "SELECT ref, body FROM entelos.objects WHERE store_id = $1", s.id)
	if err != nil {
		return fault(err)
	}
	var ref string
	var body []byte
	if _, err := pgx.ForEachRow(rows, []any{&ref, &body}, func() error {
		if lifecycle.ContentRef(body) != ref {
			return invalid("the body of " + ref + " does not match its reference")
		}
		return nil
	}); err != nil {
		return fault(err)
	}
	if err := checkStateObjects(ctx, tx, s.id); err != nil {
		return fault(err)
	}

	if err := s.checkScopeHistory(ctx, tx); err != nil {
		return fault(err)
	}

	if _, err := s.load(ctx, tx, headSeq, headCursor); err != nil {
		return fault(err)
	}
	return nil
}

// Check all historical index rows, including closed rows. State paths use
// the codec's separator (byte 1). Exact references contain no escaped path
// characters. The value of a scalar reference is a quoted string and LF.
// See docs/SUPPORT.md for the reference positions and their limits.
// The database performs the anti-join; the client retains at most one ref.
func checkStateObjects(ctx context.Context, tx pgx.Tx, storeID int64) error {
	var ref string
	err := tx.QueryRow(ctx, `WITH paths AS NOT MATERIALIZED (
		SELECT string_to_array(path, chr(1)) AS p, value, since
		FROM entelos.state WHERE store_id = $1
	), refs AS (
		SELECT p[3] AS ref, since FROM paths
		WHERE cardinality(p) = 3 AND p[2] IN
			('reviews', 'tasks', 'outbox', 'case_candidates', 'signatures', 'activations', 'suspensions')
		UNION ALL
		SELECT substring(value FROM 2 FOR 71) AS ref, since FROM paths
		WHERE value = '"' || substring(value FROM 2 FOR 71) || '"' || chr(10)
		AND (
			(cardinality(p) = 3 AND p[2] IN
				('heads', 'sources', 'plans', 'events', 'receipts', 'case_candidates', 'signatures', 'activations', 'suspensions'))
			OR (cardinality(p) = 4 AND (
				p[2] = 'executors'
				OR (p[2] = 'decision_stream' AND p[3] = 'decisions')
				OR (p[2] = 'workers' AND p[4] IN ('event_ref', 'snapshot_ref'))
				OR (p[2] = 'tasks' AND p[4] IN ('observation_ref', 'correction_snapshot'))
				OR (p[2] = 'outbox' AND p[4] = 'event_ref')
			))
			OR (cardinality(p) = 5 AND p[2] = 'reviews' AND p[4] IN ('reports', 'decisions'))
		)
	)
	SELECT r.ref FROM refs r
	WHERE r.ref ~ $2 AND NOT EXISTS (
		SELECT 1 FROM entelos.objects o
		WHERE o.store_id = $1 AND o.ref = r.ref AND o.since <= r.since
	) LIMIT 1`, storeID, refPattern.String()).Scan(&ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return invalid("a state index references an absent object: " + ref)
}

func invalid(message string) error {
	return lifecycle.NewFault("invalid_store", message, "store")
}
