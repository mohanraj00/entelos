package pgstore_test

import (
	"os"
	"reflect"
	"slices"
	"testing"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
	"github.com/mohanraj00/entelos/src/lifecycle-core/protocol"
)

// TestApprovalScopeWithAndWithoutIndex runs every case of the existing
// approval-scope file through the protocol adapter on PostgreSQL. This
// fixture uses only source, record and inspect, so no CEL process is needed.
func TestApprovalScopeWithAndWithoutIndex(t *testing.T) {
	pool := testPool(t)
	raw, err := os.ReadFile("../../protocol/approval/vectors/approval-scope.json")
	if err != nil {
		t.Fatal(err)
	}
	value, err := lifecycle.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	doc := value.(lifecycle.Object)
	schemas, err := protocol.LoadSchemas("../../protocol/schema")
	if err != nil {
		t.Fatal(err)
	}
	if err := schemas.LoadApproval(protocol.ApprovalDir("../../protocol/schema")); err != nil {
		t.Fatal(err)
	}
	for _, indexed := range []bool{true, false} {
		name := "full-scan"
		if indexed {
			name = "scope-index"
		}
		t.Run(name, func(t *testing.T) {
			storeName := newName(t)
			store := open(t, pool, storeName)
			if !indexed {
				exec(t, pool, "UPDATE entelos.stores SET scope_indexed=NULL WHERE name=$1", storeName)
				store = open(t, pool, storeName)
			}
			bound := map[string]string{}
			for _, raw := range doc["steps"].(lifecycle.Array) {
				step := raw.(lifecycle.Object)
				principal := step["principal"].(string)
				identity := doc["principals"].(lifecycle.Object)[principal].(lifecycle.Object)
				context := lifecycle.Object{}
				for key, val := range doc["context"].(lifecycle.Object) {
					context[key] = val
				}
				if scope, ok := doc["principal_scopes"].(lifecycle.Object)[principal]; ok {
					context["scope"] = scope
				}
				context["actor"], context["roles"] = identity["actor"], identity["roles"]
				host, err := lifecycle.NewHost(store, nil, context)
				if err != nil {
					t.Fatal(err)
				}
				request := scopeSubstitute(t, step["request"], bound).(lifecycle.Object)
				actual := protocol.NewAdapter(host, schemas).Message(request)
				// The vector's symbols bind opaque references and cursors.
				// Every other field must match the fixed vector expectation.
				expected := step["expect"].(lifecycle.Object)["response"]
				if !scopeMatch(expected, actual, bound) {
					t.Fatalf("case %v: got %s; want %s", step["name"], lifecycle.Encode(actual), lifecycle.Encode(expected))
				}
			}
			counts := scopeCounts(t, pool, storeID(t, pool, storeName))
			if len(counts) == 0 || slices.Contains(counts, -1) == indexed {
				t.Fatalf("scope counts %v", counts)
			}
		})
	}
}

func scopeSubstitute(t *testing.T, value any, bound map[string]string) any {
	t.Helper()
	switch value := value.(type) {
	case lifecycle.Object:
		if name, ok := value["$use"].(string); ok && len(value) == 1 {
			ref, ok := bound[name]
			if !ok {
				t.Fatalf("unknown vector capture %s", name)
			}
			return ref
		}
		out := lifecycle.Object{}
		for key, v := range value {
			out[key] = scopeSubstitute(t, v, bound)
		}
		return out
	case lifecycle.Array:
		out := make(lifecycle.Array, len(value))
		for i, v := range value {
			out[i] = scopeSubstitute(t, v, bound)
		}
		return out
	default:
		return value
	}
}

func scopeMatch(expected, actual any, bound map[string]string) bool {
	switch expected := expected.(type) {
	case lifecycle.Object:
		if len(expected) == 1 {
			if name, ok := expected["$capture"].(string); ok {
				ref, ok := actual.(string)
				if !ok || ref == "" {
					return false
				}
				if old, exists := bound[name]; exists && old != ref {
					return false
				}
				bound[name] = ref
				return true
			}
			if name, ok := expected["$use"].(string); ok {
				return bound[name] != "" && actual == bound[name]
			}
			if expected["$type"] == "string" {
				_, ok := actual.(string)
				return ok
			}
		}
		obj, ok := actual.(lifecycle.Object)
		if !ok || len(obj) != len(expected) {
			return false
		}
		for k, v := range expected {
			got, has := obj[k]
			if !has || !scopeMatch(v, got, bound) {
				return false
			}
		}
		return true
	case lifecycle.Array:
		list, ok := actual.(lifecycle.Array)
		if !ok || len(list) != len(expected) {
			return false
		}
		for i, v := range expected {
			if !scopeMatch(v, list[i], bound) {
				return false
			}
		}
		return true
	default:
		return reflect.DeepEqual(expected, actual)
	}
}
