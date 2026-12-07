// Package pgstore is a PostgreSQL adapter of the lifecycle storage port.
//
// One database holds many stores. Each store has a name, and a read or a
// write of one store never sees another store. The caller gives the
// connection pool, so the adapter never reads a connection string or a
// password. Run Migrate one time before the first Open.
//
// A write stores only the changed state rows and the new objects. A
// request key that already succeeded gives its original result from an
// index. Apply gets an empty requests map, and Read gives the full map.
// HeadCursor reads just the current cursor. An embedded Host can call
// AcquireWriterTurn to queue writers of one store before reading the
// cursor. The turn uses a connection in addition to the one Transact
// needs. Transact still gives stale_revision when it loses the root
// compare-and-swap.
//
// See docs/STABILITY.md for the stability contract, docs/SUPPORT.md for
// operating limits and src/cel-lifecycle/storage-port.md for the port.
package pgstore
