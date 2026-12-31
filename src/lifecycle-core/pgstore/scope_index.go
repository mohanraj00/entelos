package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// maxScopeBytes limits the encoded scopes that one read keeps. Above it,
// the read uses the ordinary scan. A test can set it.
var maxScopeBytes = 16 << 20

// insertIndexedRevision adds a revision, its new scopes and its scope
// count in one statement. If the revision before it has no count, the
// index is not complete, and this revision adds no scope and has no count.
const insertIndexedRevision = `WITH prior AS (
	SELECT CASE WHEN $2::bigint = 1 THEN 0 ELSE (SELECT record_scope_count FROM entelos.revisions
		WHERE store_id = $1::bigint AND seq = $2::bigint - 1) END AS n
), added AS (
	INSERT INTO entelos.record_scopes (store_id, ref, since, scope)
	SELECT $1::bigint, u.ref, $2::bigint, u.scope
	FROM prior, unnest($4::text[], $5::text[]) AS u (ref, scope)
	WHERE prior.n IS NOT NULL
	ON CONFLICT (store_id, ref) DO NOTHING
	RETURNING 1
)
INSERT INTO entelos.revisions (store_id, seq, cursor, record_scope_count)
SELECT $1::bigint, $2::bigint, $3::text, prior.n + (SELECT count(*) FROM added) FROM prior`

// recordScope gives the canonical encoding of the scope of a record body
// and the identity of that encoding. A record without a string scope has
// the encoding of null. The full scan gives the raw value for such a record.
// The two paths agree for a Host with a string scope: both refuse the record.
// The encoding escapes a NUL byte, which PostgreSQL text cannot store.
func recordScope(body []byte) (ref, encoded string, record bool, err error) {
	scope, record, err := lifecycle.RecordScope(body)
	if err != nil || !record {
		return "", "", false, err
	}
	if _, ok := scope.(string); !ok {
		scope = nil
	}
	raw := lifecycle.Encode(scope)
	return lifecycle.ContentRef(raw), string(raw), true, nil
}

// stagedScopes gives the distinct scopes of the staged records, including
// records that the state does not name. It gives false if the store has no
// index or a record has no readable scope. The index is then not complete
// at this revision and each later one, so reads keep the faults of the scan.
func (s *Store) stagedScopes(staged map[string][]byte) (refs, scopes []string, indexed bool) {
	if !s.scopeIndexed {
		return nil, nil, false
	}
	seen := map[string]bool{}
	refs, scopes = []string{}, []string{}
	for _, body := range staged {
		ref, encoded, record, err := recordScope(body)
		if err != nil {
			return nil, nil, false
		}
		if record && !seen[ref] {
			seen[ref] = true
			refs, scopes = append(refs, ref), append(scopes, encoded)
		}
	}
	return refs, scopes, true
}

// RecordScopeIndex reads the scopes at this reader's immutable cursor. It
// does not use the state cache. A missing count, a different number of
// rows, or a row that does not agree with its identity gives false, and
// the caller uses the scan.
func (r reader) RecordScopeIndex() ([]any, bool, error) {
	if !r.s.scopeIndexed {
		return nil, false, nil
	}
	scopes := []any{}
	if r.seq == 0 {
		return scopes, true, nil
	}
	rows, err := r.s.pool.Query(context.Background(), `SELECT r.record_scope_count, x.ref, x.scope
		FROM entelos.revisions r LEFT JOIN entelos.record_scopes x ON x.store_id = r.store_id AND x.since <= r.seq
		WHERE r.store_id = $1 AND r.seq = $2`, r.s.id, r.seq)
	if err != nil {
		return nil, false, fault(err)
	}
	defer rows.Close()
	var count *int64
	total := 0
	for rows.Next() {
		var ref, encoded *string
		if err := rows.Scan(&count, &ref, &encoded); err != nil {
			return nil, false, fault(err)
		}
		if count == nil {
			return nil, false, nil
		}
		if ref == nil {
			continue // no scope at this cursor
		}
		if total += len(*encoded); total > maxScopeBytes || lifecycle.ContentRef([]byte(*encoded)) != *ref {
			return nil, false, nil
		}
		scope, err := lifecycle.Decode([]byte(*encoded))
		if _, ok := scope.(string); err != nil || !ok && scope != nil {
			return nil, false, nil
		}
		scopes = append(scopes, scope)
	}
	if err := rows.Err(); err != nil {
		return nil, false, fault(err)
	}
	if count == nil || *count != int64(len(scopes)) {
		return nil, false, nil
	}
	return scopes, true, nil
}

// checkScopeHistory derives the index from the immutable bodies, in
// revision order, after Check verified their content hashes. It keeps one
// body and the identity of each distinct scope.
func (s *Store) checkScopeHistory(ctx context.Context, tx pgx.Tx) error {
	if !s.scopeIndexed {
		var stray bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM entelos.revisions WHERE store_id = $1 AND record_scope_count IS NOT NULL)
			OR EXISTS (SELECT 1 FROM entelos.record_scopes WHERE store_id = $1)`, s.id).Scan(&stray)
		if err == nil && stray {
			err = invalid("a store without a scope index has index rows")
		}
		return err
	}
	stored := map[string]int64{}
	rows, err := tx.Query(ctx, "SELECT ref, since, scope FROM entelos.record_scopes WHERE store_id = $1", s.id)
	if err != nil {
		return err
	}
	var ref, scope string
	var since int64
	if _, err := pgx.ForEachRow(rows, []any{&ref, &since, &scope}, func() error {
		if lifecycle.ContentRef([]byte(scope)) != ref {
			return invalid("a scope index row does not match its identity")
		}
		stored[ref] = since
		return nil
	}); err != nil {
		return err
	}

	rows, err = tx.Query(ctx, `SELECT r.seq, r.record_scope_count, o.body
		FROM entelos.revisions r LEFT JOIN entelos.objects o ON o.store_id = r.store_id AND o.since = r.seq
		WHERE r.store_id = $1 ORDER BY r.seq`, s.id)
	if err != nil {
		return err
	}
	// found has each scope of the complete revisions, and added has the
	// new scopes of the current revision.
	found, added := map[string]bool{}, map[string]bool{}
	complete := true
	var current int64
	var expected *int64
	compare := func() error {
		if complete {
			for ref := range added {
				if stored[ref] != current {
					return invalid("the scope index differs from the objects")
				}
				found[ref] = true
			}
			clear(added)
		}
		if complete != (expected != nil) || complete && *expected != int64(len(found)) {
			return invalid("the scope count of a revision differs from its objects")
		}
		return nil
	}
	var seq int64
	var count *int64
	var body []byte
	if _, err := pgx.ForEachRow(rows, []any{&seq, &count, &body}, func() error {
		if seq != current {
			if current != 0 {
				if err := compare(); err != nil {
					return err
				}
			}
			current, expected = seq, count
		}
		if !complete || body == nil {
			return nil
		}
		ref, _, record, err := recordScope(body)
		if err != nil {
			complete = false
		} else if record && !found[ref] {
			added[ref] = true
		}
		return nil
	}); err != nil {
		return err
	}
	if current != 0 {
		if err := compare(); err != nil {
			return err
		}
	}
	if len(stored) != len(found) {
		return invalid("the scope index has a scope with no object")
	}
	return nil
}
