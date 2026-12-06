package lifecycle

// The adapter interface of the storage port. A store adapter in another
// package uses these declarations to implement Store. The stores of this
// package use the same rules. See src/cel-lifecycle/storage-port.md.

import (
	"bytes"
	"maps"
)

// ObjectReader reads committed object bodies by their store handle, for
// store adapters. Each body must be the exact envelope bytes that the
// adapter stored. A view checks each body against its content reference.
// ReadObject reads one body. EachObject gives the body of each handle to
// visit, in handle order, for a scope scan, and keeps no body after the
// call.
type ObjectReader interface {
	ReadObject(handle string) ([]byte, error)
	EachObject(handles []string, visit func(body []byte) error) error
}

// NewStoreView gives a view at a cursor, for store adapters. The view
// keeps its own copy of state and entries, so the adapter can keep and
// change its own. entries maps an object name ("o-" and the hex digest of
// the content reference) to the store handle that reader reads. reader
// must not be nil.
func NewStoreView(reader ObjectReader, cursor string, state Object, entries map[string]string) *View {
	return newView(readerSource{reader}, cursor, cloneState(state), maps.Clone(entries))
}

type readerSource struct{ reader ObjectReader }

func (s readerSource) object(handle string) ([]byte, error) { return s.reader.ReadObject(handle) }

func (s readerSource) eachObject(handles []string, visit func(body []byte) error) error {
	return s.reader.EachObject(handles, visit)
}

// Staged gives a copy of the objects that the transaction of this view
// staged, for store adapters. Each key is a content reference, and each
// value is the envelope body of that reference. An adapter writes each of
// them in the same commit as the new root.
func (v *View) Staged() map[string][]byte {
	out := make(map[string][]byte, len(v.pending))
	for ref, body := range v.pending {
		out[ref] = bytes.Clone(body)
	}
	return out
}

// RunCommitSteps runs the commit steps of this view in their order, for
// store adapters. Transact calls it after the adapter owns the root update
// (it holds the lock, or the compare-and-swap can no longer fail because of
// another writer) and before the adapter makes the update visible. If it
// gives an error, the adapter keeps nothing of the write and gives that
// error. A panic in a step is an error. A Host publishes a record from a
// commit step, so an adapter that does not call it must not embed
// CommitSteps.
func (v *View) RunCommitSteps() error { return runSteps(v.steps) }

// CommitSteps marks a store adapter that calls View.RunCommitSteps in each
// Transact, for store adapters. Embed it in the adapter type. A Host with a
// publisher refuses a store without this mark (publish_unsupported).
type CommitSteps struct{}

func (CommitSteps) runsCommitSteps() {}

// CheckRequestKey checks the request key of Transact, for store adapters.
// A key is a nonempty string of at most 128 characters. Else it gives
// invalid_request.
func CheckRequestKey(key any) (string, error) { return checkKey(key) }

// RequestDigest gives the identity of a request payload, for store
// adapters. An adapter keeps it with the result of a request key. A later
// Transact with the same key and the same digest gives the original
// result. A different digest gives idempotency_conflict.
func RequestDigest(payload any) string { return requestDigest(payload) }
