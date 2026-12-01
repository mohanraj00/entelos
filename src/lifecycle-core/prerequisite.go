package lifecycle

// The prerequisites of a content candidate,
// src/protocol/content/PREREQUISITE.md.

// maxRequires is the largest number of entries of the manifest field
// requires.
const maxRequires = 16

// requiresOf gives the requires entries of a snapshot or of an event, or
// nil. A record without the field has no prerequisite.
func requiresOf(record Object) Array {
	list, _ := record["requires"].(Array)
	return list
}

// copyRequires gives a copy of a requires list, so that two records do not
// share one value.
func copyRequires(list Array) Array {
	out := make(Array, 0, len(list))
	for _, x := range list {
		out = append(out, copyObject(object(x)))
	}
	return out
}

// prerequisiteServed is true if the head of an entry is a subject that the
// Host serves. A content snapshot always has the scope of the Host.
func (h *Host) prerequisiteServed(entry Object) bool {
	return within(upstreamSubject(entry), h.ctxList("functions"))
}

// prerequisiteSelected is true if the head of an entry selects the ref of
// the entry at one date, at the root of the view. It is the selection of
// resolve. A head that the Host does not serve selects nothing.
func (h *Host) prerequisiteSelected(v *View, entry Object, at any) bool {
	if !h.prerequisiteServed(entry) {
		return false
	}
	order, active := h.live(v, upstreamSubject(entry), at)
	if len(active) == 0 {
		return false
	}
	snapshot := h.scoped(v, item(active[order[0]], "snapshot_ref"), "snapshot")
	return snapshotKind(snapshot) == contentKind && equal(item(item(snapshot, "candidate"), "ref"), entry["ref"])
}

// prerequisiteCovered applies the two conditions of the activation check to
// one entry and one interval. The dated selection of a subject changes only
// at the from date and the until date of an event of that subject. Thus the
// check examines the from date of the interval and each such date in it.
func (h *Host) prerequisiteCovered(v *View, entry Object, from, until any) bool {
	if !h.prerequisiteServed(entry) {
		return false
	}
	probe := Object{"function": upstreamSubject(entry), "scope": h.ctx("scope")}
	dates := []any{from}
	for _, event := range h.events(v) {
		if !same(event, probe) {
			continue
		}
		for _, name := range []string{"from", "until"} {
			if date := item(event, name); lessEqual(from, date) && less(date, until) {
				dates = append(dates, date)
			}
		}
	}
	for _, date := range dates {
		if !h.prerequisiteSelected(v, entry, date) {
			return false
		}
	}
	return true
}

// checkPrerequisites is the activation check of PREREQUISITE.md. It refuses
// the activation of a snapshot whose prerequisite is not selected for each
// date of the interval of the snapshot.
func (h *Host) checkPrerequisites(v *View, snapshot Object) {
	for _, x := range requiresOf(snapshot) {
		entry := object(x)
		if !h.prerequisiteCovered(v, entry, item(snapshot, "from"), item(snapshot, "until")) {
			fail("prerequisite_not_active", "the head "+upstreamSubject(entry)+
				" does not select the required candidate for each date of the activation", "admission")
		}
	}
}

// prerequisiteView gives the requires field of a read: each entry with the
// result of the test in selected.
func prerequisiteView(list Array, test func(entry Object) bool) Array {
	out := Array{}
	for _, x := range list {
		entry := object(x)
		out = append(out, merge(copyObject(entry), Object{"selected": test(entry)}))
	}
	return out
}
