package pgstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// SchemaVersion is the version of the database schema that this adapter
// reads and writes. A later version only adds tables, nullable columns or
// indexes. It never writes an object body, a cursor, a state row or a
// request result again.
const SchemaVersion = 2

// The key of the advisory lock that serializes Migrate calls.
const migrateLock = 0x454e544c50470001

// The tables are in the PostgreSQL schema "entelos". Each row has the ID
// of its store, and each query filters on it.
const schemaV1 = `
CREATE SCHEMA IF NOT EXISTS entelos;
CREATE TABLE entelos.schema_version (
	one boolean PRIMARY KEY CHECK (one),
	version integer NOT NULL
);
CREATE TABLE entelos.stores (
	id bigserial PRIMARY KEY,
	name text NOT NULL UNIQUE,
	uid text NOT NULL,
	head_seq bigint NOT NULL DEFAULT 0,
	head_cursor text NOT NULL DEFAULT ''
);
CREATE TABLE entelos.revisions (
	store_id bigint NOT NULL REFERENCES entelos.stores (id),
	seq bigint NOT NULL,
	cursor text NOT NULL,
	PRIMARY KEY (store_id, seq),
	UNIQUE (store_id, cursor)
);
CREATE TABLE entelos.objects (
	store_id bigint NOT NULL,
	ref text COLLATE "C" NOT NULL,
	since bigint NOT NULL,
	body bytea NOT NULL,
	PRIMARY KEY (store_id, ref),
	FOREIGN KEY (store_id, since) REFERENCES entelos.revisions (store_id, seq)
);
CREATE INDEX objects_since ON entelos.objects (store_id, since);
CREATE TABLE entelos.state (
	store_id bigint NOT NULL,
	path text COLLATE "C" NOT NULL,
	since bigint NOT NULL,
	until bigint,
	value text NOT NULL,
	PRIMARY KEY (store_id, path, since),
	FOREIGN KEY (store_id, since) REFERENCES entelos.revisions (store_id, seq),
	FOREIGN KEY (store_id, until) REFERENCES entelos.revisions (store_id, seq)
);
CREATE UNIQUE INDEX state_live ON entelos.state (store_id, path) WHERE until IS NULL;
CREATE INDEX state_since ON entelos.state (store_id, since);
CREATE INDEX state_until ON entelos.state (store_id, until) WHERE until IS NOT NULL;
CREATE TABLE entelos.requests (
	store_id bigint NOT NULL,
	key bytea NOT NULL,
	since bigint NOT NULL,
	payload_ref text NOT NULL,
	result bytea NOT NULL,
	PRIMARY KEY (store_id, key),
	FOREIGN KEY (store_id, since) REFERENCES entelos.revisions (store_id, seq)
);
CREATE INDEX requests_since ON entelos.requests (store_id, since);
`

// The scope index is additive. record_scopes has one row for each distinct
// record scope of a store, with the revision that first has it. A revision
// with a count has a complete index of that many scopes. A store created
// before v2 has a null scope_indexed marker and continues to use the full
// object scan.
const schemaV2 = `
ALTER TABLE entelos.stores ADD COLUMN scope_indexed boolean;
ALTER TABLE entelos.revisions ADD COLUMN record_scope_count bigint;
CREATE TABLE entelos.record_scopes (
	store_id bigint NOT NULL,
	ref text COLLATE "C" NOT NULL,
	since bigint NOT NULL,
	scope text NOT NULL,
	PRIMARY KEY (store_id, ref),
	FOREIGN KEY (store_id, since) REFERENCES entelos.revisions (store_id, seq)
);
`

var namePattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

// Migrate creates the schema of this adapter in the database of pool, or
// checks it. It runs in one transaction, and a concurrent Migrate waits
// for it. A database with a later schema version gives invalid_store and
// does not change.
func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fault(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(migrateLock)); err != nil {
		return fault(err)
	}
	version, err := schemaVersion(ctx, tx)
	switch {
	case err != nil:
		return fault(err)
	case version == SchemaVersion:
		return nil
	case version != 0 && version != 1:
		return versionFault(version)
	}
	if version == 0 {
		if _, err := tx.Exec(ctx, schemaV1); err != nil {
			return fault(err)
		}
	}
	if _, err := tx.Exec(ctx, schemaV2); err != nil {
		return fault(err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO entelos.schema_version (one, version) VALUES (true, $1) ON CONFLICT (one) DO UPDATE SET version = EXCLUDED.version", SchemaVersion); err != nil {
		return fault(err)
	}
	return fault(tx.Commit(ctx))
}

// schemaVersion gives 0 if the schema does not exist.
func schemaVersion(ctx context.Context, q querier) (int, error) {
	var exists bool
	if err := q.QueryRow(ctx, "SELECT to_regclass('entelos.schema_version') IS NOT NULL").Scan(&exists); err != nil || !exists {
		return 0, err
	}
	var version int
	err := q.QueryRow(ctx, "SELECT version FROM entelos.schema_version").Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return -1, nil
	}
	return version, err
}

func versionFault(version int) error {
	if version == 0 {
		return lifecycle.NewFault("invalid_store", "the entelos schema does not exist; run Migrate first", "store")
	}
	return lifecycle.NewFault("invalid_store", "the entelos schema has version "+strconv.Itoa(version)+
		"; this adapter reads version "+strconv.Itoa(SchemaVersion), "store")
}

// Open gives the named store in the database of pool, and creates it if it
// does not exist. A name has 1 to 128 characters of A-Z, a-z, 0-9, ".",
// "_" and "-". The schema must have SchemaVersion, else Open gives
// invalid_store and changes nothing. The caller owns the pool and closes
// it after its last use of the store.
func Open(ctx context.Context, pool *pgxpool.Pool, name string) (*Store, error) {
	if !namePattern.MatchString(name) {
		return nil, lifecycle.NewFault("invalid_store", "a store name has 1 to 128 characters of A-Z, a-z, 0-9, '.', '_' and '-'", "store")
	}
	version, err := schemaVersion(ctx, pool)
	if err != nil {
		return nil, fault(err)
	}
	if version != SchemaVersion {
		return nil, versionFault(version)
	}
	uid := make([]byte, 16)
	if _, err := rand.Read(uid); err != nil {
		return nil, fault(err)
	}
	s := &Store{pool: pool}
	if _, err := pool.Exec(ctx, "INSERT INTO entelos.stores (name, uid, scope_indexed) VALUES ($1, $2, true) ON CONFLICT (name) DO NOTHING",
		name, hex.EncodeToString(uid)); err != nil {
		return nil, fault(err)
	}
	if err := pool.QueryRow(ctx, "SELECT id, uid, coalesce(scope_indexed, false) FROM entelos.stores WHERE name = $1", name).Scan(&s.id, &s.uid, &s.scopeIndexed); err != nil {
		return nil, fault(err)
	}
	return s, nil
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// stale is the fault of a write that lost the compare-and-swap.
func stale() error {
	return lifecycle.NewFault("stale_revision", "root CAS lost; capture the current root, re-evaluate and retry with backoff", "")
}

// fault gives a lifecycle fault for an error. It keeps a fault. A lock
// that is not available (55P03) is stale_revision. Each other error is
// store_error with only the SQLSTATE code, so that no row value, host or
// user name goes to a caller.
func fault(err error) error {
	if err == nil {
		return nil
	}
	var f *lifecycle.Fault
	if errors.As(err, &f) {
		return f
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if pg.Code == "55P03" {
			return stale()
		}
		return lifecycle.NewFault("store_error", "PostgreSQL error "+pg.Code, "store")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return lifecycle.NewFault("store_error", "PostgreSQL request stopped", "store")
	}
	return lifecycle.NewFault("store_error", "PostgreSQL connection or protocol error", "store")
}
