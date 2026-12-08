package storetest

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"sync"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// VolumeConfig is the configuration of RunVolume.
type VolumeConfig struct {
	// Points are the record counts to measure at, in ascending order. A
	// record is one receipt of an invoke request. Each point is more than
	// one.
	Points []int
	// Phases are the writer counts of the phases, in their order. Each
	// phase uses a new store. Each writer has its own store handle and its
	// own Host. Nil is one phase with one writer.
	Phases []int
	// Open gives a new handle of the named store. The first call for a
	// name gives an empty store. Each later call for the name gives another
	// handle of the same store. The caller closes each handle.
	Open func(t testing.TB, name string) lifecycle.Store
	// AcquireWrite gives the cursor and a release function for one attempt.
	// Nil uses Read(nil) to get the cursor.
	AcquireWrite func(lifecycle.Store) (cursor string, release func(), err error)
	// Size gives the size in bytes of the named store. Nil records zero.
	Size func(t testing.TB, name string) int64
	// Limit is the bound of a write p95 and of the first-request retry. A
	// point over the limit is a test failure, and its phase stops. Zero is
	// one second.
	Limit time.Duration
	// Progress, if not nil, gets each point when it is measured.
	Progress func(VolumePoint)
}

// VolumePoint is one row of the volume table. Each time is in
// milliseconds.
type VolumePoint struct {
	Writers int `json:"writers"`
	Records int `json:"records"`
	// The write times since the previous point. A write time starts at the
	// start of the first attempt and includes each wait, stale_revision
	// retry and backoff.
	WriteP50 float64 `json:"write_p50_ms"`
	WriteP95 float64 `json:"write_p95_ms"`
	WriteMax float64 `json:"write_max_ms"`
	// Retries is the count of stale_revision retries since the previous
	// point. MaxRetries is the largest count for one write.
	Retries    int `json:"stale_retries"`
	MaxRetries int `json:"max_retries_one_write"`
	// FirstRetry is the time of a retry of the first invoke request, with
	// its original key, payload and expected revision.
	FirstRetry   float64 `json:"first_retry_ms"`
	InspectHead  float64 `json:"inspect_head_ms"`
	ReadHead     float64 `json:"read_head_ms"`
	InspectEarly float64 `json:"inspect_early_ms"`
	Events       float64 `json:"decision_events_ms"`
	Bytes        int64   `json:"store_bytes"`
}

// RunVolume measures a store as its record count grows. A phase with N
// writers uses the store "volume-<N>". A writer retries a write after
// stale_revision, with exponential backoff and jitter. RunVolume gives the
// measured points of each phase.
func RunVolume(t *testing.T, c VolumeConfig) []VolumePoint {
	t.Helper()
	if c.Limit == 0 {
		c.Limit = time.Second
	}
	phases := c.Phases
	if phases == nil {
		phases = []int{1}
	}
	var points []VolumePoint
	for _, writers := range phases {
		points = append(points, volumePhase(t, c, max(writers, 1))...)
	}
	return points
}

type volumeStore struct {
	c       VolumeConfig
	name    string
	w       *world
	measure lifecycle.Store
	// first is the first invoke request, and original is its outcome.
	first, original object
	early           string
}

func volumePhase(t *testing.T, c VolumeConfig, writers int) []VolumePoint {
	t.Helper()
	v := &volumeStore{c: c, name: "volume-" + strconv.Itoa(writers), w: newWorld(t)}
	v.measure = c.Open(t, v.name)
	v.prepare(t)
	handles := make([]*lifecycle.Host, writers)
	for i := range handles {
		handles[i] = v.w.host(c.Open(t, v.name), "caller", "caller")
	}
	var points []VolumePoint
	written := 1 // prepare wrote the first record
	for _, mark := range c.Points {
		var mu sync.Mutex
		var times []time.Duration
		point := VolumePoint{Writers: writers}
		next := written
		var wg sync.WaitGroup
		for i, h := range handles {
			wg.Go(func() {
				for {
					mu.Lock()
					if next >= mark {
						mu.Unlock()
						return
					}
					n := next
					next++
					mu.Unlock()
					d, retries, err := v.invoke(h, i, n)
					mu.Lock()
					if err != nil {
						t.Errorf("record %d: %v", n+1, err)
						next = mark
					}
					times = append(times, d)
					point.Retries += retries
					point.MaxRetries = max(point.MaxRetries, retries)
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if t.Failed() {
			return points
		}
		written = mark
		point.Records = written
		point.WriteP50, point.WriteP95, point.WriteMax = quantiles(times)
		v.measurePoint(t, &point)
		points = append(points, point)
		if c.Progress != nil {
			c.Progress(point)
		}
		limit := float64(c.Limit.Microseconds()) / 1000
		if point.WriteP95 > limit || point.FirstRetry > limit {
			t.Errorf("%d writers at %d records: write p95 %.1f ms, first retry %.1f ms, limit %.0f ms",
				writers, written, point.WriteP95, point.FirstRetry, limit)
			return points
		}
	}
	return points
}

// prepare qualifies and loads the workload, then writes the first record.
func (v *volumeStore) prepare(t *testing.T) {
	t.Helper()
	s := v.measure
	decision := v.w.decided(s)
	v.w.must(s, "reviewer", "reviewer", "activate", object{"decision_ref": decision, "targets": array{}})
	v.w.must(s, "worker", "worker", "load", object{"function": ruleFunction, "date": "2026-11-15"})
	v.early = head(t, s).Cursor
	v.first = with(invokeFields(-1), object{"op": "invoke", "expected_revision": v.early, "request_key": "first"})
	out, err := v.w.host(s, "caller", "caller").Handle(v.first)
	if err != nil {
		t.Fatalf("first record: %v", err)
	}
	v.original = with(out.(object), object{"reused": true})
}

func invokeFields(n int) object {
	return object{"function": ruleFunction, "date": "2026-11-15", "expected_bundle_ref": bundleRef("pass"),
		"inputs": object{"state": "ready-" + strconv.Itoa(n)}}
}

// invoke writes record n through writer i. It gives the write time and the
// count of stale_revision retries.
func (v *volumeStore) invoke(h *lifecycle.Host, i, n int) (time.Duration, int, error) {
	q := with(invokeFields(n), object{"op": "invoke", "request_key": fmt.Sprintf("w%d-%d", i, n)})
	begin := time.Now()
	backoff := time.Millisecond
	for retries := 0; ; retries++ {
		err := v.invokeAttempt(h, q)
		var f *lifecycle.Fault
		if err == nil || !errors.As(err, &f) || f.Code != "stale_revision" {
			return time.Since(begin), retries, err
		}
		time.Sleep(backoff/2 + rand.N(backoff))
		backoff = min(2*backoff, 64*time.Millisecond)
	}
}

func (v *volumeStore) invokeAttempt(h *lifecycle.Host, q object) error {
	if v.c.AcquireWrite == nil {
		root, err := h.Store.Read(nil)
		if err != nil {
			return err
		}
		q["expected_revision"] = root.Cursor
	} else {
		cursor, release, err := v.c.AcquireWrite(h.Store)
		if err != nil {
			return err
		}
		defer release()
		q["expected_revision"] = cursor
	}
	_, err := h.Handle(q)
	return err
}

func (v *volumeStore) measurePoint(t *testing.T, point *VolumePoint) {
	t.Helper()
	timed := func(h *lifecycle.Host, q object, check func(any) error) float64 {
		begin := time.Now()
		out, err := h.Handle(q)
		ms := float64(time.Since(begin).Microseconds()) / 1000
		if err == nil && check != nil {
			err = check(out)
		}
		if err != nil {
			t.Errorf("%s at %d records: %v", q["op"], point.Records, err)
		}
		return ms
	}
	point.FirstRetry = timed(v.w.host(v.measure, "caller", "caller"), v.first, func(out any) error {
		if !bytes.Equal(lifecycle.Encode(out), lifecycle.Encode(v.original)) {
			return errors.New("the retry differs from the original cursor or result")
		}
		return nil
	})
	reviewer := v.w.host(v.measure, "reviewer", "reviewer")
	point.InspectHead = timed(reviewer, object{"op": "inspect"}, nil)
	// Inspect warmed this handle at the head.
	begin := time.Now()
	_, err := v.measure.Read(nil)
	point.ReadHead = float64(time.Since(begin).Microseconds()) / 1000
	if err != nil {
		t.Errorf("read head at %d records: %v", point.Records, err)
	}
	point.InspectEarly = timed(reviewer, object{"op": "inspect", "cursor": v.early}, nil)
	events := v.w.host(v.measure, "events", "event_reader")
	point.Events = timed(events, object{"op": "decision_events", "limit": lifecycle.Int{Text: "256"}}, nil)
	if v.c.Size != nil {
		point.Bytes = v.c.Size(t, v.name)
	}
}

func quantiles(d []time.Duration) (p50, p95, max float64) {
	if len(d) == 0 {
		return 0, 0, 0
	}
	s := append([]time.Duration{}, d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	ms := func(x time.Duration) float64 { return float64(x.Microseconds()) / 1000 }
	return ms(s[len(s)/2]), ms(s[len(s)*95/100]), ms(s[len(s)-1])
}
