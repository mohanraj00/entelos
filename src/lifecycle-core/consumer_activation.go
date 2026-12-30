package lifecycle

import "strings"

// ConsumerSubject names the trusted local subject. For a CEL bundle use
// Scope and Function. For content use Scope, Collection and Partition.
// The reference check derives the content function from the two names.
type ConsumerSubject struct {
	Scope      string `json:"scope"`
	Function   string `json:"function,omitempty"`
	Collection string `json:"collection,omitempty"`
	Partition  string `json:"partition,omitempty"`
}

// ConsumerActive names one content head and its active candidate reference.
type ConsumerActive struct {
	Collection string `json:"collection"`
	Partition  string `json:"partition"`
	Ref        string `json:"ref"`
}

// ConsumerEvent is one identity from the trusted accepted history for the
// local subject and signer. RecordKind is activation or suspension.
type ConsumerEvent struct {
	EventRef   string `json:"event_ref"`
	RecordRef  string `json:"record_ref"`
	RecordKind string `json:"record_kind"`
}

// ConsumerInput supplies only local trusted state and the received bytes.
// Head is nil when unknown, points at an empty string for a known first
// head, and otherwise points at the current candidate reference. Manifest
// is required for an activation, and the suspension check ignores it.
// Events is nil for unknown history and empty for a known empty history.
// The application retains these identities until verified checkpoint
// evidence permits safe compaction.
type ConsumerInput struct {
	Signed   []byte           `json:"signed"`
	KeySet   []byte           `json:"keyset"`
	Subject  ConsumerSubject  `json:"subject"`
	Head     *string          `json:"head"`
	Active   []ConsumerActive `json:"active"`
	Manifest []byte           `json:"manifest"`
	Events   []ConsumerEvent  `json:"events"`
}

// ConsumerResult has a closed refusal code, replayed for an already
// accepted identical delivery, or ok for a new verified record. Record,
// RecordRef and RecordKind are available only for ok.
type ConsumerResult struct {
	Code       string `json:"code"`
	Record     Object `json:"record,omitempty"`
	RecordRef  string `json:"record_ref,omitempty"`
	RecordKind string `json:"record_kind,omitempty"`
}

// CheckPublished checks a signed activation or suspension against local
// trusted state. It does not change that state, use a clock or call a Host.
// The caller owns history completeness, applicability and item checks.
func CheckPublished(input ConsumerInput) ConsumerResult {
	keys, err := ParseKeySet(input.KeySet)
	if err != nil {
		return consumerVerificationFailure(err)
	}
	// Selecting a verifier from the untrusted envelope does not admit the
	// record. The selected verifier checks the signature and signed kind.
	doc, _ := Decode(input.Signed)
	verify := VerifyActivation
	if lookupAny(doc, "record_kind") == suspensionKind {
		verify = VerifySuspension
	}
	verified, err := verify(input.Signed, keys)
	if err != nil {
		return consumerVerificationFailure(err)
	}
	record := verified["record"].(Object)
	kind := verified["record_kind"].(string)
	if !consumerSubjectMatches(input.Subject, record, kind) {
		return ConsumerResult{Code: "subject_mismatch"}
	}
	events, known := consumerEventHistory(input.Events)
	if !known {
		return ConsumerResult{Code: "invalid_consumer_state"}
	}
	recordRef := verified["record_ref"].(string)
	if previous, exists := events[record["event_ref"].(string)]; exists {
		if previous.RecordRef != recordRef || previous.RecordKind != kind {
			return ConsumerResult{Code: "event_conflict"}
		}
		return ConsumerResult{Code: "replayed"}
	}
	if kind == activationKind {
		if input.Head == nil {
			return ConsumerResult{Code: "head_unknown"}
		}
		if record["base"] != *input.Head {
			return ConsumerResult{Code: "base_mismatch"}
		}
		candidate := record["candidate"].(Object)
		if !consumerManifestMatches(candidate, input.Manifest) {
			return ConsumerResult{Code: "candidate_mismatch"}
		}
		if !consumerRequiresMatch(record, input.Active) {
			return ConsumerResult{Code: "requires_mismatch"}
		}
	} else {
		for _, target := range record["targets"].(Array) {
			if _, exists := events[target.(string)]; !exists {
				return ConsumerResult{Code: "target_mismatch"}
			}
		}
	}
	return ConsumerResult{Code: "ok", Record: record, RecordRef: recordRef, RecordKind: kind}
}

func consumerEventHistory(history []ConsumerEvent) (map[string]ConsumerEvent, bool) {
	if history == nil {
		return nil, false
	}
	events := make(map[string]ConsumerEvent, len(history))
	for _, event := range history {
		if !refPattern.MatchString(event.EventRef) || !refPattern.MatchString(event.RecordRef) ||
			(event.RecordKind != activationKind && event.RecordKind != suspensionKind) {
			return nil, false
		}
		if _, exists := events[event.EventRef]; exists {
			return nil, false
		}
		events[event.EventRef] = event
	}
	return events, true
}

func consumerVerificationFailure(err error) ConsumerResult {
	if fault, ok := err.(*Fault); ok {
		return ConsumerResult{Code: fault.Code}
	}
	return ConsumerResult{Code: "invalid_signed_record"}
}

func consumerSubjectMatches(subject ConsumerSubject, record Object, kind string) bool {
	if subject.Scope == "" || record["scope"] != subject.Scope {
		return false
	}
	if subject.Collection == "" && subject.Partition == "" {
		if subject.Function == "" || strings.HasPrefix(subject.Function, contentPrefix) || record["function"] != subject.Function {
			return false
		}
		return kind == suspensionKind || record["candidate"].(Object)["kind"] == celKind
	}
	if subject.Function != "" || !contentName.MatchString(subject.Collection) || !contentName.MatchString(subject.Partition) {
		return false
	}
	if record["function"] != contentPrefix+subject.Collection+"/"+subject.Partition {
		return false
	}
	return kind == suspensionKind || (record["candidate"].(Object)["kind"] == contentKind && record["collection"] == subject.Collection && record["partition"] == subject.Partition)
}

func consumerManifestMatches(candidate Object, manifest []byte) bool {
	if manifest == nil {
		return false
	}
	if candidate["kind"] == contentKind {
		return candidate["ref"] == ByteDigest(manifest)
	}
	return candidate["ref"] == ContentRef(Envelope("application/vnd.cel-handoff.bundle+json", manifest))
}

func consumerRequiresMatch(record Object, active []ConsumerActive) bool {
	requires, _ := record["requires"].(Array)
	for _, raw := range requires {
		required := raw.(Object)
		matches := 0
		for _, candidate := range active {
			if candidate.Collection == required["collection"] && candidate.Partition == required["partition"] {
				if candidate.Ref != required["ref"] {
					return false
				}
				matches++
			}
		}
		if matches != 1 {
			return false
		}
	}
	return true
}
