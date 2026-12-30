package pgstore

import (
	"context"
	"errors"
	"slices"

	"github.com/jackc/pgx/v5"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// scopeSet holds canonical scalar encodings. Null denotes a record without
// a string scope. A non-record makes no entry. Encoded strings work even
// when the scope contains a NUL byte, which PostgreSQL text cannot store.
// An index must not cause a previously valid write to fail because its
// summary cannot fit in a practical PostgreSQL value. Above this bound,
// the store keeps the ordinary scan behavior.
const maxScopeSummaryBytes = 16 << 20

type scopeSet map[string]any

func (s scopeSet) add(body []byte) error {
	scope, record, err := lifecycle.RecordScope(body)
	if err == nil && record {
		if _, ok := scope.(string); !ok {
			scope = nil
		}
		s[string(lifecycle.Encode(scope))] = scope
	}
	return err
}

func (s scopeSet) values() lifecycle.Array {
	keys := make([]string, 0, len(s))
	for key := range s {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	values := make(lifecycle.Array, 0, len(keys))
	for _, key := range keys {
		values = append(values, s[key])
	}
	return values
}

func (s scopeSet) summary() (string, string) {
	raw := lifecycle.Encode(s.values())
	return string(raw), lifecycle.ContentRef(raw)
}

// decodeScopes accepts a canonical distinct set only with its stored
// identity. Missing, partial or malformed summaries use the scan.
func decodeScopes(raw, ref *string) (scopeSet, bool) {
	if raw == nil || ref == nil || len(*raw) > maxScopeSummaryBytes || lifecycle.ContentRef([]byte(*raw)) != *ref {
		return nil, false
	}
	decoded, err := lifecycle.Decode([]byte(*raw))
	values, ok := decoded.(lifecycle.Array)
	if err != nil || !ok {
		return nil, false
	}
	set := scopeSet{}
	for _, value := range values {
		if _, ok := value.(string); !ok && value != nil {
			return nil, false
		}
		set[string(lifecycle.Encode(value))] = value
	}
	canonical, _ := set.summary()
	return set, canonical == *raw
}

func (s *Store) scopeIndex(ctx context.Context, q querier, seq int64) (scopeSet, bool, error) {
	if !s.scopeIndexed {
		return nil, false, nil
	}
	if seq == 0 {
		return scopeSet{}, true, nil
	}
	var body, ref *string
	err := q.QueryRow(ctx, "SELECT record_scopes, record_scopes_ref FROM entelos.revisions WHERE store_id = $1 AND seq = $2", s.id, seq).Scan(&body, &ref)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	set, complete := decodeScopes(body, ref)
	return set, complete, nil
}

// RecordScopeIndex reads the summary at this reader's immutable cursor.
// It does not use the state cache, so an incomplete index uses the scan
// even if a previous Read saw a complete index.
func (r reader) RecordScopeIndex() ([]any, bool, error) {
	set, complete, err := r.s.scopeIndex(context.Background(), r.s.pool, r.seq)
	if err != nil || !complete {
		return nil, false, fault(err)
	}
	return []any(set.values()), true, nil
}

// nextScopeIndex is called under the root lock. A new store starts with an
// empty, complete set. Every staged record is classified here, including
// records that the state does not name. A parse failure leaves the summary
// absent at this revision and its successors, so reads retain scan faults.
func (s *Store) nextScopeIndex(ctx context.Context, tx pgx.Tx, seq int64, staged map[string][]byte) (*string, *string, error) {
	set, complete, err := s.scopeIndex(ctx, tx, seq)
	if err != nil || !complete {
		return nil, nil, err
	}
	for _, body := range staged {
		if err := set.add(body); err != nil {
			return nil, nil, nil
		}
	}
	raw, ref := set.summary()
	if len(raw) > maxScopeSummaryBytes {
		return nil, nil, nil
	}
	return &raw, &ref, nil
}

// checkScopeHistory derives expected summaries from the immutable bodies,
// in revision order, after Check verified their content hashes. It retains
// one body and the distinct scopes.
func (s *Store) checkScopeHistory(ctx context.Context, tx pgx.Tx) error {
	if !s.scopeIndexed {
		var stray bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM entelos.revisions WHERE store_id = $1
			AND (record_scopes IS NOT NULL OR record_scopes_ref IS NOT NULL))`, s.id).Scan(&stray)
		if err != nil {
			return err
		}
		if stray {
			return invalid("a legacy store has scope index summaries")
		}
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT r.seq, r.record_scopes, r.record_scopes_ref, o.ref, o.body
		FROM entelos.revisions r LEFT JOIN entelos.objects o ON o.store_id = r.store_id AND o.since = r.seq
		WHERE r.store_id = $1 ORDER BY r.seq, o.ref`, s.id)
	if err != nil {
		return err
	}
	defer rows.Close()
	set := scopeSet{}
	complete := true
	var current int64
	var expectedBody, expectedRef *string
	compare := func() error {
		if current == 0 {
			return nil
		}
		if complete {
			body, ref := set.summary()
			if len(body) > maxScopeSummaryBytes {
				complete = false
				set = nil
			} else if expectedBody != nil && expectedRef != nil && body == *expectedBody && ref == *expectedRef {
				return nil
			}
		}
		if !complete && expectedBody == nil && expectedRef == nil {
			return nil
		}
		return invalid("a revision scope index differs from its objects")
	}
	for rows.Next() {
		var seq int64
		var summary, summaryRef, objectRef *string
		var body []byte
		if err := rows.Scan(&seq, &summary, &summaryRef, &objectRef, &body); err != nil {
			return err
		}
		if seq != current {
			if err := compare(); err != nil {
				return err
			}
			current, expectedBody, expectedRef = seq, summary, summaryRef
		}
		if complete && objectRef != nil && set.add(body) != nil {
			complete = false
			set = nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	return compare()
}
