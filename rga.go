package main

import (
	"fmt"
	"sort"
)

// element is one character of a replicated text. Left is the id of the element
// it was inserted after, which is fixed for ever: that is what lets a merge
// rebuild the same order everywhere. Dead marks a deleted character, kept as a
// tombstone so later inserts that point at it still find their place.
type element struct {
	ID   ID     `json:"id"`
	Left *ID    `json:"left,omitempty"`
	Char string `json:"char"`
	Dead bool   `json:"dead,omitempty"`
}

// RGA is a replicated growable array: a sequence CRDT for collaborative text.
// Elements are never moved or renumbered, only added and tombstoned, and
// concurrent inserts at the same position are ordered by element id, so every
// replica that has seen the same set of elements renders the same string.
type RGA struct {
	Elements []element `json:"elements"`
	index    map[string]int
}

func (r *RGA) ensure() {
	if r.index != nil {
		return
	}
	r.index = make(map[string]int, len(r.Elements))
	for i, e := range r.Elements {
		r.index[e.ID.String()] = i
	}
}

func (r *RGA) reindex() {
	r.index = make(map[string]int, len(r.Elements))
	for i, e := range r.Elements {
		r.index[e.ID.String()] = i
	}
}

// add inserts one element if it is not already known. It reports whether the
// element was new.
func (r *RGA) add(e element) bool {
	r.ensure()
	key := e.ID.String()
	if i, ok := r.index[key]; ok {
		if e.Dead {
			r.Elements[i].Dead = true
		}
		return false
	}
	r.Elements = append(r.Elements, e)
	r.index[key] = len(r.Elements) - 1
	return true
}

// children groups elements by the id they were inserted after, so the render
// walk can visit them in order.
func (r *RGA) children() map[string][]element {
	r.ensure()
	kids := make(map[string][]element, len(r.Elements))
	for _, e := range r.Elements {
		parent := ""
		if e.Left != nil {
			parent = e.Left.String()
		}
		kids[parent] = append(kids[parent], e)
	}
	return kids
}

// order returns the ids of every element, live and dead, in rendered order.
func (r *RGA) order() []ID {
	kids := r.children()
	out := make([]ID, 0, len(r.Elements))
	var walk func(parent string)
	walk = func(parent string) {
		group := kids[parent]
		// Concurrent inserts at the same place are ordered by id, descending:
		// a deterministic rule is all that matters, not which one it is.
		sort.Slice(group, func(i, j int) bool { return group[j].ID.Before(group[i].ID) })
		for _, e := range group {
			out = append(out, e.ID)
			walk(e.ID.String())
		}
	}
	walk("")
	return out
}

// String renders the live characters.
func (r *RGA) String() string {
	kids := r.children()
	var b []byte
	var walk func(parent string)
	walk = func(parent string) {
		group := kids[parent]
		sort.Slice(group, func(i, j int) bool { return group[j].ID.Before(group[i].ID) })
		for _, e := range group {
			if !e.Dead {
				b = append(b, e.Char...)
			}
			walk(e.ID.String())
		}
	}
	walk("")
	return string(b)
}

// InsertAt puts text at a visible index: 0 is the start, len is the end. The
// new element is created by id, so the caller decides which replica and
// sequence number it belongs to.
func (r *RGA) InsertAt(index int, text string, id ID) (ID, error) {
	order := r.order()
	if index < 0 || index > r.visibleLen() {
		return ID{}, fmt.Errorf("insert index %d is outside 0..%d", index, r.visibleLen())
	}
	// Find the element to insert after: the one at visible index-1.
	var left *ID
	if index > 0 {
		seen := 0
		for _, eid := range order {
			if r.isDead(eid) {
				continue
			}
			seen++
			if seen == index {
				copyOf := eid
				left = &copyOf
				break
			}
		}
	}
	last := ID{}
	for i, ch := range splitChars(text) {
		newID := ID{Node: id.Node, Seq: id.Seq + uint64(i)}
		e := element{ID: newID, Char: ch}
		if i == 0 {
			if left != nil {
				l := *left
				e.Left = &l
			}
		} else {
			prev := last
			e.Left = &prev
		}
		r.add(e)
		last = newID
	}
	return last, nil
}

// InsertAfter is the same operation addressed by element id instead of index,
// which is what a real editor sends: an anchor that survives concurrent edits.
func (r *RGA) InsertAfter(left ID, text string, id ID) (ID, error) {
	last := ID{}
	for i, ch := range splitChars(text) {
		newID := ID{Node: id.Node, Seq: id.Seq + uint64(i)}
		e := element{ID: newID, Char: ch}
		if i == 0 {
			if !left.IsZero() {
				l := left
				e.Left = &l
			}
		} else {
			prev := last
			e.Left = &prev
		}
		if !r.add(e) {
			return ID{}, fmt.Errorf("element %s already exists", newID)
		}
		last = newID
	}
	return last, nil
}

// DeleteAt tombstones the character at a visible index.
func (r *RGA) DeleteAt(index int) error {
	seen := 0
	for _, eid := range r.order() {
		if r.isDead(eid) {
			continue
		}
		if seen == index {
			r.markDead(eid)
			return nil
		}
		seen++
	}
	return fmt.Errorf("delete index %d is outside 0..%d", index, r.visibleLen()-1)
}

func (r *RGA) isDead(id ID) bool {
	r.ensure()
	i, ok := r.index[id.String()]
	return ok && r.Elements[i].Dead
}

func (r *RGA) markDead(id ID) {
	r.ensure()
	if i, ok := r.index[id.String()]; ok {
		r.Elements[i].Dead = true
	}
}

func (r *RGA) visibleLen() int {
	n := 0
	for _, e := range r.Elements {
		if !e.Dead {
			n++
		}
	}
	return n
}

// Merge adds every element the other replica knows and keeps any tombstone
// either side has seen. Deletion wins over insertion for the same element,
// which is safe because an element is only ever deleted by someone who has
// seen it.
func (r *RGA) Merge(o *RGA) {
	if o == nil {
		return
	}
	for _, e := range o.Elements {
		r.add(e)
	}
	r.reindex()
}

// splitChars splits text into characters, keeping multi-byte characters whole.
func splitChars(text string) []string {
	out := make([]string, 0, len(text))
	for _, ch := range text {
		out = append(out, string(ch))
	}
	return out
}
