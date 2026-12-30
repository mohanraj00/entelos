package pgstore_test

// A trial fixture. It is not a part of the source under test, and it is the
// same file for both versions. It uses synthetic records only.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/pgstore"
	"github.com/mohanraj00/entelos/src/lifecycle-core/storetest"
)

type scopeTrial struct {
	Version, Error           string
	Round, Scopes            int
	Objects, IndexRows       int64
	IndexBytes, HistoryBytes int64
	CheckMS, InspectMS       float64
	InspectCode, WrongCode   string
	WriteMS                  []float64
	P50, P95                 float64
}

func TestScopeTrial(t *testing.T) {
	version, out := os.Getenv("TRIAL_VERSION"), os.Getenv("TRIAL_OUT")
	pool := testPool(t)
	ms := func(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }
	round := 1
	if os.Getenv("TRIAL_ROUND") == "2" {
		round = 2
	}
	sizes := []int{1, 1000, 10000, 20000}
	if round == 2 {
		slices.Reverse(sizes)
	}
	for _, d := range sizes {
		r := scopeTrial{Version: version, Round: round, Scopes: d}
		name := newName(t)
		s := open(t, pool, name)
		id := storeID(t, pool, name)
		cursor := ""
		want := map[string]bool{}
		write := func(key string, from, n int) {
			res, err := s.Transact(cursor, key, nil, func(v *lifecycle.View) (any, error) {
				for i := from; i < from+n; i++ {
					// The expected content reference comes from literal bytes.
					body := fmt.Sprintf("application/vnd.cel-lifecycle.receipt+json\x00{\"format\":\"entelos.record/1\",\"n\":\"%06d\",\"scope\":\"scope-%06d\"}\n", i, i%d)
					ref := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body)))
					if got := v.Put("receipt", lifecycle.Object{"n": fmt.Sprintf("%06d", i), "scope": fmt.Sprintf("scope-%06d", i%d)}); got != ref {
						t.Fatalf("object %d has the reference %s", i, got)
					}
					want[ref] = true
				}
				return nil, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			cursor = res["cursor"].(string)
		}
		for i := range 40 {
			write(fmt.Sprint("seed-", i), i*500, 500)
		}
		for i := range 200 {
			start := time.Now()
			write(fmt.Sprint("write-", i), 20000+i, 1)
			r.WriteMS = append(r.WriteMS, ms(time.Since(start)))
		}
		sorted := slices.Sorted(slices.Values(r.WriteMS))
		r.P50, r.P95 = sorted[99], sorted[189]
		scan := func(sql string, to ...any) {
			if err := pool.QueryRow(t.Context(), sql, id).Scan(to...); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := pool.Query(t.Context(), "SELECT ref FROM entelos.objects WHERE store_id=$1", id)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var ref string
			if err := rows.Scan(&ref); err != nil || !want[ref] {
				t.Fatalf("object %s is not expected: %v", ref, err)
			}
			r.Objects++
		}
		if rows.Err() != nil || r.Objects != int64(len(want)) {
			t.Fatalf("%d objects, want %d", r.Objects, len(want))
		}
		start := time.Now()
		if err := pgstore.Check(t.Context(), pool, name); err != nil {
			t.Fatal(err)
		}
		r.CheckMS = ms(time.Since(start))
		h := scopeHost(t, s, "scope-000000")
		start = time.Now()
		_, err = h.Handle(lifecycle.Object{"op": "inspect"})
		r.InspectMS, r.InspectCode = ms(time.Since(start)), storetest.Code(err)
		if expect := map[bool]string{true: "", false: "scope_mismatch"}[d == 1]; r.InspectCode != expect {
			t.Fatalf("inspect gave %q", r.InspectCode)
		}
		wrong := "\"scope-x\"\n"
		if version == "rows" {
			scan("SELECT count(*), sum(octet_length(scope)+octet_length(ref)+16), sum(octet_length(scope)+octet_length(ref)+16) FROM entelos.record_scopes WHERE store_id=$1", &r.IndexRows, &r.IndexBytes, &r.HistoryBytes)
			var counted int64
			scan("SELECT record_scope_count FROM entelos.revisions WHERE store_id=$1 ORDER BY seq DESC LIMIT 1", &counted)
			if r.IndexRows != int64(d) || counted != int64(d) {
				t.Fatalf("%d rows and count %d", r.IndexRows, counted)
			}
			exec(t, pool, "UPDATE entelos.record_scopes SET scope=$2, ref=$3 WHERE store_id=$1 AND scope='\"scope-000000\"'||chr(10)", id, wrong, lifecycle.ContentRef([]byte(wrong)))
		} else {
			scan("SELECT count(*), max(octet_length(record_scopes)), sum(octet_length(record_scopes)) FROM entelos.revisions WHERE store_id=$1", &r.IndexRows, &r.IndexBytes, &r.HistoryBytes)
			wrong = "[" + wrong[:len(wrong)-1] + "]\n"
			exec(t, pool, "UPDATE entelos.revisions SET record_scopes=$2, record_scopes_ref=$3 WHERE store_id=$1 AND seq=240", id, wrong, lifecycle.ContentRef([]byte(wrong)))
		}
		if r.WrongCode = storetest.Code(pgstore.Check(t.Context(), pool, name)); r.WrongCode != "invalid_store" {
			t.Fatalf("a planted wrong scope gave %q", r.WrongCode)
		}
		line, _ := json.Marshal(r)
		f, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		f.Write(append(line, '\n'))
		f.Close()
		fmt.Printf("%s round=%d scopes=%d p50=%.2f p95=%.2f check=%.0f inspect=%.1f history=%d\n", version, round, d, r.P50, r.P95, r.CheckMS, r.InspectMS, r.HistoryBytes)
	}
}
