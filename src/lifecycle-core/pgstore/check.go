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
// object body, an inconsistent head or an invalid revision bound gives
// invalid_store. A successful check does not prove a restore is complete
// because it can miss an absent object row that a later read reports as
// artifact_unavailable.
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
	err = tx.QueryRow(ctx, "SELECT id, uid, head_seq, head_cursor FROM entelos.stores WHERE name = $1", name).
		Scan(&s.id, &s.uid, &headSeq, &headCursor)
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

	if _, err := s.load(ctx, tx, headSeq, headCursor); err != nil {
		return fault(err)
	}
	return nil
}

func invalid(message string) error {
	return lifecycle.NewFault("invalid_store", message, "store")
}
