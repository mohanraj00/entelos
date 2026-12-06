package protocol

// A small JSON Schema 2020-12 validator. It supports only the keywords that
// the files in src/protocol/schema use.

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// Schemas holds the envelope definitions and one schema for each operation.
type Schemas struct {
	Envelope   lifecycle.Object            // the $defs of envelope.schema.json
	Operations map[string]lifecycle.Object // the $defs of each <operation>.schema.json
	// Approval holds the $defs of the approval API 1.1 schemas. Protocol
	// 1.1 uses each of them in place of the 1.0 schema of the same name.
	// Without them, the adapter supports protocol 1.0 only.
	Approval   map[string]lifecycle.Object
	approval12 map[string]lifecycle.Object
	// approval13 holds the protocol 1.3 overrides of the content workflow.
	approval13 map[string]lifecycle.Object
	// approval14 holds the protocol 1.4 schemas: the rebase, and the
	// requires field of the two reads.
	approval14 map[string]lifecycle.Object
	// approval15 holds the protocol 1.5 schemas: the policy write and read
	// of POLICY.md.
	approval15 map[string]lifecycle.Object
	patterns   map[string]*regexp.Regexp
}

// ApprovalDir gives the approval schema directory next to the 1.0 schema
// directory: src/protocol/approval/schema.
func ApprovalDir(schemaDir string) string {
	return filepath.Join(schemaDir, "..", "approval", "schema")
}

// LoadApproval reads the approval API 1.1 schemas and any 1.2, 1.3, 1.4 and 1.5 overrides. The file
// credentials.schema.json is the sidecar credentials file, not an operation.
func (s *Schemas) LoadApproval(dir string) error {
	paths, err := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	if err != nil {
		return err
	}
	ops := map[string]lifecycle.Object{}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".schema.json")
		if name == "credentials" {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		value, err := lifecycle.Decode(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		doc, ok := value.(lifecycle.Object)
		defs, hasDefs := doc["$defs"].(lifecycle.Object)
		if !ok || !hasDefs || doc["x-entelos-protocol"] != "1.1" {
			return fmt.Errorf("%s: a $defs object and x-entelos-protocol 1.1 are required", path)
		}
		if err := s.compile(doc, path); err != nil {
			return err
		}
		_, hasBody := defs["request_body"].(lifecycle.Object)
		_, hasResult := defs["result"].(lifecycle.Object)
		access := doc["x-entelos-access"]
		if !hasBody || !hasResult || (access == "read") != lifecycle.Reads[name] || (access != "read" && access != "write") {
			return fmt.Errorf("%s: request_body, result and an access that agrees with the Host are required", path)
		}
		ops[name] = defs
	}
	if len(ops) == 0 {
		return fmt.Errorf("%s: no approval operation schema", dir)
	}
	s.Approval = ops
	// Version 1.2 overrides its changed operations. Keep the
	// 1.1 definitions intact for old clients and schema users.
	paths, err = filepath.Glob(filepath.Join(dir, "1.2", "*.schema.json"))
	if err != nil {
		return err
	}
	latest := map[string]lifecycle.Object{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		value, err := lifecycle.Decode(raw)
		if err != nil {
			return err
		}
		doc, ok := value.(lifecycle.Object)
		defs, has := doc["$defs"].(lifecycle.Object)
		if !ok || !has || doc["x-entelos-protocol"] != "1.2" {
			return fmt.Errorf("%s: invalid approval 1.2 schema", path)
		}
		if err := s.compile(doc, path); err != nil {
			return err
		}
		name := strings.TrimSuffix(filepath.Base(path), ".schema.json")
		_, body := defs["request_body"].(lifecycle.Object)
		_, result := defs["result"].(lifecycle.Object)
		if !body || !result || (name != "proposals" && name != "proposal" && name != "propose" && name != "activate" && name != "decide" && name != "decision_events") ||
			(doc["x-entelos-access"] == "read") != lifecycle.Reads[name] {
			return fmt.Errorf("%s: invalid approval 1.2 operation", path)
		}
		latest[name] = defs
	}
	if len(latest) != 0 && len(latest) != 6 {
		return fmt.Errorf("%s: approval 1.2 needs six operation schemas", dir)
	}
	s.approval12 = latest
	if len(latest) == 0 {
		return nil
	}
	// Version 1.3 overrides the operations of the content workflow and adds
	// the three reviewer reads. It needs the 1.2 schemas.
	paths, err = filepath.Glob(filepath.Join(dir, "1.3", "*.schema.json"))
	if err != nil {
		return err
	}
	content := map[string]lifecycle.Object{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		value, err := lifecycle.Decode(raw)
		if err != nil {
			return err
		}
		doc, ok := value.(lifecycle.Object)
		defs, has := doc["$defs"].(lifecycle.Object)
		if !ok || !has || doc["x-entelos-protocol"] != "1.3" {
			return fmt.Errorf("%s: invalid protocol 1.3 schema", path)
		}
		if err := s.compile(doc, path); err != nil {
			return err
		}
		name := strings.TrimSuffix(filepath.Base(path), ".schema.json")
		_, body := defs["request_body"].(lifecycle.Object)
		_, result := defs["result"].(lifecycle.Object)
		if !body || !result || !protocol13[name] || (doc["x-entelos-access"] == "read") != lifecycle.Reads[name] {
			return fmt.Errorf("%s: invalid protocol 1.3 operation", path)
		}
		content[name] = defs
	}
	if len(content) != 0 && len(content) != len(protocol13) {
		return fmt.Errorf("%s: protocol 1.3 needs %d operation schemas", dir, len(protocol13))
	}
	s.approval13 = content
	if len(content) == 0 {
		return nil
	}
	// Version 1.4 adds the two operations of the rebase and overrides the
	// proposal read. It needs the 1.3 schemas.
	rebase, err := s.loadMinor(dir, "1.4", protocol14)
	if err != nil {
		return err
	}
	s.approval14 = rebase
	if len(rebase) == 0 {
		return nil
	}
	// Version 1.5 adds the policy write and read of POLICY.md. It needs the
	// 1.4 schemas.
	policy, err := s.loadMinor(dir, "1.5", protocol15)
	if err != nil {
		return err
	}
	s.approval15 = policy
	return nil
}

// loadMinor reads the operation schemas of one protocol minor version in
// dir/<version>. Each file must name an operation of ops, with a request
// body, a result and the access type of the Host. The set is empty or has
// each operation of ops.
func (s *Schemas) loadMinor(dir, version string, ops map[string]bool) (map[string]lifecycle.Object, error) {
	paths, err := filepath.Glob(filepath.Join(dir, version, "*.schema.json"))
	if err != nil {
		return nil, err
	}
	out := map[string]lifecycle.Object{}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		value, err := lifecycle.Decode(raw)
		if err != nil {
			return nil, err
		}
		doc, ok := value.(lifecycle.Object)
		defs, has := doc["$defs"].(lifecycle.Object)
		if !ok || !has || doc["x-entelos-protocol"] != version {
			return nil, fmt.Errorf("%s: invalid protocol %s schema", path, version)
		}
		if err := s.compile(doc, path); err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(path), ".schema.json")
		_, body := defs["request_body"].(lifecycle.Object)
		_, result := defs["result"].(lifecycle.Object)
		if !body || !result || !ops[name] || (doc["x-entelos-access"] == "read") != lifecycle.Reads[name] {
			return nil, fmt.Errorf("%s: invalid protocol %s operation", path, version)
		}
		out[name] = defs
	}
	if len(out) != 0 && len(out) != len(ops) {
		return nil, fmt.Errorf("%s: protocol %s needs %d operation schemas", dir, version, len(ops))
	}
	return out, nil
}

// protocol13 lists the operations that protocol 1.3 adds or changes.
var protocol13 = map[string]bool{"propose": true, "activate": true, "proposal": true, "resolve": true, "evidence": true, "promotion": true, "approval": true}

// protocol14 lists the operations that protocol 1.4 adds or changes.
var protocol14 = map[string]bool{"rebase": true, "rebase_replay": true, "proposal": true, "resolve": true}

// protocol15 lists the operations that protocol 1.5 adds.
var protocol15 = map[string]bool{"policy_decide": true, "policy_replay": true}

// protocol14Fields lists the result fields that only the 1.4 schemas
// describe, by operation.
var protocol14Fields = map[string][]string{"proposal": {"rebase", "requires"}, "resolve": {"requires"}}

// Operation gives the schema $defs of an operation for a protocol minor
// version.
func (s *Schemas) Operation(name string, minor int) (lifecycle.Object, bool) {
	if minor >= 5 {
		if defs, ok := s.approval15[name]; ok {
			return defs, true
		}
	}
	if minor >= 4 {
		if defs, ok := s.approval14[name]; ok {
			return defs, true
		}
	}
	if minor >= 3 {
		if defs, ok := s.approval13[name]; ok {
			return defs, true
		}
	}
	if minor >= 2 {
		if defs, ok := s.approval12[name]; ok {
			return defs, true
		}
	}
	if minor >= 1 {
		if defs, ok := s.Approval[name]; ok {
			return defs, true
		}
	}
	defs, ok := s.Operations[name]
	return defs, ok
}

// requestError is a protocol failure before the Host gets the request.
type requestError struct{ code, message string }

func (e *requestError) Error() string { return e.code + ": " + e.message }

func invalid(format string, args ...any) *requestError {
	return &requestError{"invalid_request", fmt.Sprintf(format, args...)}
}

// LoadSchemas reads each *.schema.json file in dir. Each operation schema must
// have a request body, a result and an access type that agrees with the Host
// read operations.
func LoadSchemas(dir string) (*Schemas, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.schema.json"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("%s: no *.schema.json files", dir)
	}
	s := &Schemas{Operations: map[string]lifecycle.Object{}, patterns: map[string]*regexp.Regexp{}}
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		value, err := lifecycle.Decode(raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		doc, ok := value.(lifecycle.Object)
		defs, hasDefs := doc["$defs"].(lifecycle.Object)
		if !ok || !hasDefs {
			return nil, fmt.Errorf("%s: no $defs object", path)
		}
		if err := s.compile(doc, path); err != nil {
			return nil, err
		}
		name := strings.TrimSuffix(filepath.Base(path), ".schema.json")
		if name == "envelope" {
			s.Envelope = defs
			continue
		}
		_, hasBody := defs["request_body"].(lifecycle.Object)
		_, hasResult := defs["result"].(lifecycle.Object)
		if !hasBody || !hasResult {
			return nil, fmt.Errorf("%s: request_body and result are required", path)
		}
		access := doc["x-entelos-access"]
		if (access == "read") != lifecycle.Reads[name] || (access != "read" && access != "write") {
			return nil, fmt.Errorf("%s: x-entelos-access does not agree with the Host read operations", path)
		}
		s.Operations[name] = defs
	}
	for _, name := range []string{"version", "request", "success", "failure", "diagnostic"} {
		if _, ok := s.Envelope[name].(lifecycle.Object); !ok {
			return nil, fmt.Errorf("%s: envelope definition %q is missing", dir, name)
		}
	}
	if len(s.Operations) == 0 {
		return nil, fmt.Errorf("%s: no operation schema", dir)
	}
	return s, nil
}

// compile prepares each pattern. A pattern must match the full string, as in
// ECMA-262, so a trailing newline does not match "$".
func (s *Schemas) compile(node any, where string) error {
	switch v := node.(type) {
	case lifecycle.Object:
		for k, x := range v {
			if p, ok := x.(string); ok && k == "pattern" {
				if !strings.HasPrefix(p, "^") || !strings.HasSuffix(p, "$") {
					return fmt.Errorf("%s: pattern %q must start with ^ and end with $", where, p)
				}
				re, err := regexp.Compile(`\A(?:` + p[1:len(p)-1] + `)\z`)
				if err != nil {
					return fmt.Errorf("%s: %w", where, err)
				}
				s.patterns[p] = re
				continue
			}
			if err := s.compile(x, where); err != nil {
				return err
			}
		}
	case lifecycle.Array:
		for _, x := range v {
			if err := s.compile(x, where); err != nil {
				return err
			}
		}
	}
	return nil
}

func count(v any) int {
	switch n := v.(type) {
	case lifecycle.Int:
		i, err := strconv.Atoi(n.Text)
		if err == nil {
			return i
		}
	case int:
		return n
	}
	return 0
}

func sameValue(a, b any) bool {
	x, err1 := Canonical(a)
	y, err2 := Canonical(b)
	return err1 == nil && err2 == nil && string(x) == string(y)
}

// bigInt gives an integer value or a schema bound as an exact integer. A
// float64 bound, as encoding/json decodes it, must have an integer value.
// Any other value is not an integer, and the result is an error.
func bigInt(v any) (*big.Int, error) {
	var text string
	switch n := v.(type) {
	case lifecycle.Int:
		text = n.Text
	case int, int64:
		text = fmt.Sprint(n)
	case float64:
		text = strconv.FormatFloat(n, 'f', -1, 64)
	}
	i, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return nil, fmt.Errorf("schema bound is not an integer: %v", v)
	}
	return i, nil
}

func isInteger(v any) bool {
	switch v.(type) {
	case lifecycle.Int, int, int64:
		return true
	}
	return false
}

// Validate checks value against schema. root holds the $defs for "$ref".
func (s *Schemas) Validate(schema lifecycle.Object, value any, where string, root lifecycle.Object) error {
	if ref, ok := schema["$ref"].(string); ok {
		name, found := strings.CutPrefix(ref, "#/$defs/")
		target, isObject := root[name].(lifecycle.Object)
		if !found || !isObject {
			return fmt.Errorf("unsupported $ref: %s", ref)
		}
		return s.Validate(target, value, where, root)
	}
	if kind, ok := schema["type"].(string); ok {
		var match bool
		switch kind {
		case "object":
			_, match = value.(lifecycle.Object)
		case "array":
			_, match = value.(lifecycle.Array)
		case "string":
			_, match = value.(string)
		case "boolean":
			_, match = value.(bool)
		case "integer":
			match = isInteger(value)
		default:
			return fmt.Errorf("unsupported type: %s", kind)
		}
		if !match {
			return invalid("%s must be of type %s", where, kind)
		}
	}
	if c, ok := schema["const"]; ok && !sameValue(value, c) {
		return invalid("%s must be %s", where, lifecycle.Encode(c))
	}
	if list, ok := schema["enum"].(lifecycle.Array); ok {
		found := false
		for _, x := range list {
			found = found || sameValue(value, x)
		}
		if !found {
			return invalid("%s is not an allowed value", where)
		}
	}
	if str, ok := value.(string); ok {
		// maxLength and minLength count Unicode code points.
		n := utf8.RuneCountInString(str)
		if n < count(schema["minLength"]) {
			return invalid("%s is too short", where)
		}
		if limit, has := schema["maxLength"]; has && n > count(limit) {
			return invalid("%s is too long", where)
		}
		if p, has := schema["pattern"].(string); has && !s.patterns[p].MatchString(str) {
			return invalid("%s does not match its pattern", where)
		}
	}
	if isInteger(value) {
		n, err := bigInt(value)
		if err != nil {
			return err
		}
		for _, k := range []string{"minimum", "maximum"} {
			bound, has := schema[k]
			if !has {
				continue
			}
			limit, err := bigInt(bound)
			if err != nil {
				return err
			}
			if c := n.Cmp(limit); k == "minimum" && c < 0 || k == "maximum" && c > 0 {
				return invalid("%s is out of range", where)
			}
		}
	}
	if list, ok := value.(lifecycle.Array); ok {
		if len(list) < count(schema["minItems"]) {
			return invalid("%s has too few items", where)
		}
		if items, has := schema["items"].(lifecycle.Object); has {
			for i, item := range list {
				if err := s.Validate(items, item, fmt.Sprintf("%s[%d]", where, i), root); err != nil {
					return err
				}
			}
		}
	}
	if obj, ok := value.(lifecycle.Object); ok {
		if required, has := schema["required"].(lifecycle.Array); has {
			for _, name := range required {
				if _, present := obj[name.(string)]; !present {
					return invalid("missing field: %s.%s", where, name)
				}
			}
		}
		props, _ := schema["properties"].(lifecycle.Object)
		extra, hasExtra := schema["additionalProperties"]
		names := make([]string, 0, len(obj))
		for name := range obj {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if prop, known := props[name].(lifecycle.Object); known {
				if err := s.Validate(prop, obj[name], where+"."+name, root); err != nil {
					return err
				}
			} else if hasExtra && extra == false {
				return invalid("unexpected field: %s.%s", where, name)
			} else if more, isSchema := extra.(lifecycle.Object); isSchema {
				if err := s.Validate(more, obj[name], where+"."+name, root); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
