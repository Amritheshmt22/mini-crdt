package main

import (
	"fmt"
	"strconv"
	"strings"
)

// Stamp orders two events. Time is a logical clock that only moves forward;
// Node breaks ties so that every replica makes the same choice when two events
// are concurrent and the clock cannot decide between them.
type Stamp struct {
	Time uint64 `json:"time"`
	Node string `json:"node"`
}

// After reports whether s happened after o in the total order every replica
// agrees on.
func (s Stamp) After(o Stamp) bool {
	if s.Time != o.Time {
		return s.Time > o.Time
	}
	return s.Node > o.Node
}

func (s Stamp) Equal(o Stamp) bool { return s.Time == o.Time && s.Node == o.Node }

func (s Stamp) String() string { return strconv.FormatUint(s.Time, 10) + "@" + s.Node }

// ID names one element of a sequence: which replica created it and that
// replica's local sequence number. No coordination is needed to make it unique.
type ID struct {
	Node string
	Seq  uint64
}

func (id ID) String() string { return id.Node + ":" + strconv.FormatUint(id.Seq, 10) }

// Before gives a stable order over ids, used to order concurrent inserts.
func (id ID) Before(o ID) bool {
	if id.Node != o.Node {
		return id.Node < o.Node
	}
	return id.Seq < o.Seq
}

func (id ID) Equal(o ID) bool { return id.Node == o.Node && id.Seq == o.Seq }

func (id ID) IsZero() bool { return id.Node == "" && id.Seq == 0 }

func ParseID(s string) (ID, error) {
	node, seqStr, ok := strings.Cut(s, ":")
	if !ok {
		return ID{}, fmt.Errorf("bad element id %q, want node:seq", s)
	}
	seq, err := strconv.ParseUint(seqStr, 10, 64)
	if err != nil {
		return ID{}, fmt.Errorf("bad element id %q: %w", s, err)
	}
	return ID{Node: node, Seq: seq}, nil
}
