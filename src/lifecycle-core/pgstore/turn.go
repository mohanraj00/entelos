package pgstore

import (
	"context"
	"errors"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// AcquireWriterTurn waits for this store's turn, then reads the head cursor.
// ctx and maxWait bound acquisition, including the wait for a connection.
// Expiry gives writer_turn_timeout. On success, defer release, which is safe
// to call more than once. The turn uses one connection until release or a
// 60-second idle timeout. Transact needs a separate connection and always
// checks the expected revision, even if the caller holds the turn.
func (s *Store) AcquireWriterTurn(ctx context.Context, maxWait time.Duration) (cursor string, release func(), err error) {
	ctx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return "", nil, writerTurnFault(ctx, err)
	}
	rollback := sync.OnceFunc(func() {
		// Cleanup must work after the acquisition context expires. pgx
		// closes the connection if rollback fails.
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(cleanup)
	})
	defer func() {
		if release == nil {
			rollback()
		}
	}()
	deadline, _ := ctx.Deadline()
	// Zero disables the server timeout. The context covers the exact deadline.
	ms := min(max(time.Until(deadline).Milliseconds()+1, 1), math.MaxInt32)
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = "+strconv.FormatInt(ms, 10)+
		"; SET LOCAL idle_in_transaction_session_timeout = '60s'"); err != nil {
		return "", nil, writerTurnFault(ctx, err)
	}
	// The two-integer key space keeps all store IDs distinct from Migrate's bigint key.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1, $2)", int32(s.id>>32), int32(s.id)); err != nil {
		return "", nil, writerTurnFault(ctx, err)
	}
	// A separate READ COMMITTED statement sees the last holder's write.
	_, cursor, err = s.head(ctx, tx)
	if err != nil || ctx.Err() != nil {
		return "", nil, writerTurnFault(ctx, err)
	}
	return cursor, rollback, nil
}

// AcquireWriterTurnObserved measures the wait for a writer turn, including
// connection acquisition. It has the same cursor, release and error behavior
// as AcquireWriterTurn. The caller supplies the optional collector.
func (s *Store) AcquireWriterTurnObserved(ctx context.Context, maxWait time.Duration, diagnostics *lifecycle.Diagnostics) (cursor string, release func(), err error) {
	span := diagnostics.Begin(lifecycle.DiagnosticWriterTurn)
	defer func() {
		if failure := recover(); failure != nil {
			span.End(lifecycle.DiagnosticAborted)
			panic(failure)
		}
		// The fault of a canceled wait is a store_error, which counts as a failure.
		var f *lifecycle.Fault
		if errors.As(err, &f) && f.Code == "store_error" && errors.Is(ctx.Err(), context.Canceled) {
			span.End(lifecycle.DiagnosticAborted)
			return
		}
		span.EndError(err)
	}()
	return s.AcquireWriterTurn(ctx, maxWait)
}

func writerTurnFault(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &pg) && pg.Code == "55P03") {
		return lifecycle.NewFault("writer_turn_timeout", "timed out acquiring the writer turn", "store")
	}
	if err == nil {
		err = ctx.Err()
	}
	return fault(err)
}
