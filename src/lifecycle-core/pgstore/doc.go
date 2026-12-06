// Package pgstore is a PostgreSQL adapter of the lifecycle storage port.
//
// One database holds many stores. Each store has a name, and a read or a
// write of one store never sees another store. The caller gives the
// connection pool, so the adapter never reads a connection string or a
// password. Run Migrate one time before the first Open.
//
// A write stores only the changed state rows and the new objects. A
// request key that already succeeded gives its original result from an
// index. A second writer of the same store does not wait: it gets
// stale_revision at once, and the caller must retry with backoff.
//
// See src/cel-lifecycle/storage-port.md and docs/SUPPORT.md.
package pgstore
