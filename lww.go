package main

// LWW is a last-writer-wins register: one value, plus the stamp of the write
// that set it. Two replicas that have seen different writes agree on the same
// value after a merge because the larger stamp always wins, and stamps are
// totally ordered.
type LWW struct {
	Value string `json:"value"`
	Stamp Stamp  `json:"stamp"`
}

// Set applies a write if its stamp is newer than the one already held. It
// returns false when the write is stale, which is what stops an old operation
// arriving late from overwriting a newer value.
func (l *LWW) Set(value string, stamp Stamp) bool {
	if !stamp.After(l.Stamp) {
		return false
	}
	l.Value = value
	l.Stamp = stamp
	return true
}

// Merge keeps the write with the larger stamp.
func (l LWW) Merge(o LWW) LWW {
	if o.Stamp.After(l.Stamp) {
		return o
	}
	return l
}
