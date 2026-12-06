package protocol

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	lifecycle "github.com/mohanraj00/entelos/src/lifecycle-core"
)

// Protocol constants. PROTOCOL.md and approval/APPROVAL.md state each
// value. Version is the lowest supported version. A response to a request
// that has no supported version has this version.
const (
	Version    = "1.0"
	major      = 1
	MaxFrame   = 1048576
	maxMessage = 1024
	maxID      = 128
	maxDepth   = 1000
)

// Handler runs one Host request. *lifecycle.Host is a Handler.
type Handler interface {
	Handle(request any) (any, error)
}

// PrincipalHandler runs one Host request as one principal. *lifecycle.Host
// is a PrincipalHandler.
type PrincipalHandler interface {
	HandleAs(actor string, roles []string, request any) (any, error)
}

// Principal is the actor and the roles of one credential. The operator
// writes them. A request cannot select them.
type Principal struct {
	Actor string
	Roles []string
}

// Adapter maps protocol frames to Host requests. It sends one Host request at
// a time, also when many connections are open.
type Adapter struct {
	Host    Handler
	Schemas *Schemas
	mu      sync.Mutex
}

// NewAdapter makes an adapter for one Host.
func NewAdapter(host Handler, schemas *Schemas) *Adapter {
	return &Adapter{Host: host, Schemas: schemas}
}

func requestID(request lifecycle.Object) string {
	if s, ok := request["request_id"].(string); ok {
		if n := utf8.RuneCountInString(s); n >= 1 && n <= maxID {
			return s
		}
	}
	return ""
}

// maxMinor is the highest minor version with loaded schemas.
func (a *Adapter) maxMinor() int {
	if len(a.Schemas.approval15) == len(protocol15) {
		return 5
	}
	if len(a.Schemas.approval14) == len(protocol14) {
		return 4
	}
	if len(a.Schemas.approval13) == len(protocol13) {
		return 3
	}
	if len(a.Schemas.approval12) == 6 {
		return 2
	}
	if a.Schemas.Approval != nil {
		return 1
	}
	return 0
}

// checkVersion runs before all other checks, as PROTOCOL.md states. It gives
// the minor version of the request.
func (a *Adapter) checkVersion(request lifecycle.Object) (int, error) {
	version, ok := request["protocol"]
	if !ok {
		return 0, invalid("missing field: protocol")
	}
	env := a.Schemas.Envelope
	if err := a.Schemas.Validate(env["version"].(lifecycle.Object), version, "protocol", env); err != nil {
		return 0, err
	}
	left, right, _ := strings.Cut(version.(string), ".")
	x, _ := strconv.Atoi(left)
	y, _ := strconv.Atoi(right)
	if x != major || y > a.maxMinor() {
		return 0, &requestError{"unsupported_version", fmt.Sprintf("this receiver supports protocol 1.0 to 1.%d only", a.maxMinor())}
	}
	return y, nil
}

func (a *Adapter) check(request lifecycle.Object) (string, int, error) {
	y, err := a.checkVersion(request)
	if err != nil {
		return "", 0, err
	}
	env := a.Schemas.Envelope
	if err := a.Schemas.Validate(env["request"].(lifecycle.Object), request, "request", env); err != nil {
		return "", 0, err
	}
	op := request["operation"].(string)
	defs, known := a.Schemas.Operation(op, y)
	if !known {
		return "", 0, invalid("unknown operation")
	}
	return op, y, a.Schemas.Validate(defs["request_body"].(lifecycle.Object), request["body"], "body", defs)
}

// Message maps one parsed request object to one response object. The Host
// context gives the actor and the roles.
func (a *Adapter) Message(request lifecycle.Object) lifecycle.Object {
	return a.MessageAs(nil, request)
}

// MessageAs maps one parsed request object to one response object for one
// principal. A nil principal uses the actor and the roles of the Host
// context.
func (a *Adapter) MessageAs(p *Principal, request lifecycle.Object) lifecycle.Object {
	response := a.message(p, request)
	// A response has the version of its request when this receiver supports
	// it. Each other response has the lowest supported version, 1.0.
	if _, err := a.checkVersion(request); err == nil {
		response["protocol"] = request["protocol"]
	}
	return response
}

func (a *Adapter) message(p *Principal, request lifecycle.Object) lifecycle.Object {
	id := requestID(request)
	op, y, err := a.check(request)
	if err != nil {
		var re *requestError
		if errors.As(err, &re) {
			return failure(id, re.code, "protocol", re.message)
		}
		return internal(id)
	}
	// A content subject needs protocol 1.3. Before 1.3, the schemas of
	// resolve and proposal do not describe its result.
	if op == "resolve" && y < 3 && contentSubject(request["body"].(lifecycle.Object)["function"]) {
		return unsupportedSubject(id)
	}
	q := lifecycle.Object{}
	for k, v := range request["body"].(lifecycle.Object) {
		q[k] = v
	}
	// The checked operation controls the dispatch. A body key "op" cannot
	// replace it.
	q["op"] = op
	result, err := a.handle(p, q)
	var fault *lifecycle.Fault
	switch {
	case errors.As(err, &fault):
		return failure(id, fault.Code, fault.Stage, fault.Message)
	case err != nil:
		return internal(id)
	}
	// The read publishes no state, so the adapter can refuse its result.
	if op == "proposal" && y < 3 && contentSnapshot(result) {
		return unsupportedSubject(id)
	}
	// REBASE.md and PREREQUISITE.md: the schemas before 1.4 do not describe
	// the rebase field of the proposal result or the requires field of the
	// proposal and resolve results, so a version before 1.4 does not give
	// them.
	if out, ok := result.(lifecycle.Object); ok && y < 4 {
		for _, field := range protocol14Fields[op] {
			if _, has := out[field]; has {
				copied := lifecycle.Object{}
				for k, v := range out {
					if k != field {
						copied[k] = v
					}
				}
				out, result = copied, copied
			}
		}
	}
	if op == "proposal" && y < 2 {
		if out, ok := result.(lifecycle.Object); ok {
			copied := lifecycle.Object{}
			for k, v := range out {
				if k != "evidence" {
					copied[k] = v
				}
			}
			if snapshot, ok := out["snapshot"].(lifecycle.Object); ok {
				legacy := lifecycle.Object{}
				for k, v := range snapshot {
					if k != "evidence" {
						legacy[k] = v
					}
				}
				copied["snapshot"] = legacy
			}
			result = copied
		}
	}
	if op == "decide" && y == 0 {
		result = decideResult10(result)
	}
	return lifecycle.Object{"protocol": Version, "request_id": id, "status": "ok", "result": result}
}

// contentPrefix starts the subject of a content head. CONTENT.md reserves it:
// the Host refuses a CEL bundle with a function name that starts with it.
const contentPrefix = "content:"

func contentSubject(function any) bool {
	name, _ := function.(string)
	return strings.HasPrefix(name, contentPrefix)
}

// contentSnapshot is true if the proposal result has the snapshot of a
// content candidate. A CEL snapshot has no candidate field.
func contentSnapshot(result any) bool {
	out, _ := result.(lifecycle.Object)
	snapshot, _ := out["snapshot"].(lifecycle.Object)
	_, has := snapshot["candidate"]
	return has
}

// unsupportedSubject refuses a resolve or a proposal of a content subject in
// a version before 1.3.
func unsupportedSubject(id string) lifecycle.Object {
	return failure(id, "unsupported_subject", "protocol", "a content subject needs protocol 1.3 or higher")
}

// decideResult10 keeps only decision_ref in the decide result, so the 1.0
// result does not change.
func decideResult10(result any) any {
	out, ok := result.(lifecycle.Object)
	inner, has := out["result"].(lifecycle.Object)
	if !ok || !has {
		return result
	}
	copied := lifecycle.Object{}
	for k, v := range out {
		copied[k] = v
	}
	copied["result"] = lifecycle.Object{"decision_ref": inner["decision_ref"]}
	return copied
}

// errPanic marks a Host panic. The response does not show the panic text.
var errPanic = errors.New("the host stopped with a panic")

func (a *Adapter) handle(p *Principal, q lifecycle.Object) (result any, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			result, err = nil, errPanic
		}
	}()
	if p == nil {
		return a.Host.Handle(q)
	}
	host, ok := a.Host.(PrincipalHandler)
	if !ok {
		return nil, errors.New("the host cannot run a request as a principal")
	}
	return host.HandleAs(p.Actor, p.Roles, q)
}

// Frame gives the response object for one frame payload, and true if the
// connection must close.
func (a *Adapter) Frame(payload []byte) (lifecycle.Object, bool) {
	return a.FrameAs(nil, payload)
}

// FrameAs is Frame for one principal.
func (a *Adapter) FrameAs(p *Principal, payload []byte) (lifecycle.Object, bool) {
	if len(payload) == 0 {
		return failure("", "invalid_frame", "protocol", "empty frame"), true
	}
	request, err := parse(payload)
	if err != nil {
		return failure("", "invalid_request", "protocol", err.Error()), false
	}
	return limit(a.MessageAs(p, request)), false
}

// parse is strict JSON: UTF-8, one object, no duplicate keys, integers only,
// and each integer in the I-JSON safe range.
func parse(raw []byte) (lifecycle.Object, error) {
	value, err := lifecycle.Decode(raw)
	if err != nil {
		var fault *lifecycle.Fault
		if errors.As(err, &fault) {
			return nil, errors.New(fault.Message)
		}
		return nil, err
	}
	if _, err := Canonical(value); err != nil {
		if hasFloat(value) {
			return nil, errors.New("numbers must be integers")
		}
		return nil, err
	}
	object, ok := value.(lifecycle.Object)
	if !ok {
		return nil, errors.New("a request must be a JSON object")
	}
	return object, nil
}

func hasFloat(v any) bool {
	switch x := v.(type) {
	case float64:
		return true
	case lifecycle.Array:
		for _, y := range x {
			if hasFloat(y) {
				return true
			}
		}
	case lifecycle.Object:
		for _, y := range x {
			if hasFloat(y) {
				return true
			}
		}
	}
	return false
}

// Serve reads length-prefixed frames until the end of the stream or a closing
// error. A short read is not the end of the stream.
func (a *Adapter) Serve(r io.Reader, w io.Writer) error {
	return a.serve(r, w, nil)
}

func (a *Adapter) serve(r io.Reader, w io.Writer, authorize func() (*Principal, error)) error {
	for {
		var principal *Principal
		if authorize != nil {
			p, err := authorize()
			switch err {
			case nil:
				principal = p
			case io.EOF:
				return nil
			default:
				return writeFrame(w, failure("", "unauthenticated", "authentication", errToken.Error()))
			}
		}
		header := readExact(r, 4)
		if len(header) == 0 {
			return nil
		}
		if len(header) < 4 {
			return writeFrame(w, failure("", "invalid_frame", "protocol", "truncated frame header"))
		}
		size := binary.BigEndian.Uint32(header)
		if size > MaxFrame {
			return writeFrame(w, failure("", "invalid_frame", "protocol", "frame exceeds the byte bound"))
		}
		payload := readExact(r, int(size))
		if len(payload) < int(size) {
			return writeFrame(w, failure("", "invalid_frame", "protocol", "truncated frame payload"))
		}
		response, closing := a.FrameAs(principal, payload)
		if err := writeFrame(w, response); err != nil {
			return err
		}
		if closing {
			return nil
		}
	}
}

// readExact reads until it has size bytes or the stream ends. An error from
// the reader also ends the stream.
func readExact(r io.Reader, size int) []byte {
	buf := make([]byte, size)
	n, _ := io.ReadFull(r, buf)
	return buf[:n]
}

func internal(id string) lifecycle.Object {
	return failure(id, "internal_error", "host", "the host failed with an unexpected error")
}

// failure makes a diagnostic response. Each invalid UTF-8 byte in the message
// becomes a \xNN escape. A message longer than 1024 code points is truncated.
func failure(id, code, stage, message string) lifecycle.Object {
	if !utf8.ValidString(message) {
		var b strings.Builder
		for i := 0; i < len(message); {
			r, size := utf8.DecodeRuneInString(message[i:])
			if r == utf8.RuneError && size == 1 {
				fmt.Fprintf(&b, `\x%02x`, message[i])
			} else {
				b.WriteString(message[i : i+size])
			}
			i += size
		}
		message = b.String()
	}
	if utf8.RuneCountInString(message) > maxMessage {
		runes := []rune(message)
		message = string(runes[:maxMessage-3]) + "..."
	}
	return lifecycle.Object{"protocol": Version, "request_id": id, "status": code,
		"diagnostic": lifecycle.Object{"code": code, "stage": stage, "message": message}}
}

// limit gives a response that encodes and that is in the frame bound. A result
// outside the value domain gives internal_error. A result over the bound
// gives response_too_large. The failure keeps the version of the response,
// so a 1.1 request gets a 1.1 failure.
func limit(response lifecycle.Object) lifecycle.Object {
	id, _ := response["request_id"].(string)
	body, err := Canonical(response)
	if err == nil && len(body) <= MaxFrame {
		return response
	}
	out := internal(id)
	if err == nil {
		out = failure(id, "response_too_large", "protocol", "the response exceeds the frame byte bound")
	}
	if version, ok := response["protocol"].(string); ok {
		out["protocol"] = version
	}
	return out
}

// writeFrame writes one complete frame. After a short write, it writes the
// remaining bytes again.
func writeFrame(w io.Writer, response lifecycle.Object) error {
	body, err := Canonical(limit(response))
	if err != nil {
		return err
	}
	data := make([]byte, 4, 4+len(body))
	binary.BigEndian.PutUint32(data, uint32(len(body)))
	data = append(data, body...)
	for len(data) > 0 {
		n, err := w.Write(data)
		if n > 0 {
			data = data[n:]
		}
		if err != nil {
			return err
		}
		if n <= 0 {
			return errors.New("the writer accepted no bytes")
		}
	}
	return nil
}
