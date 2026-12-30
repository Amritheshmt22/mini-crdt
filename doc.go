package main

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Document is one shared note built out of four CRDTs, one per kind of edit the
// note supports. Each field converges on its own; the document converges
// because every part of it does.
//
//	Title  last-writer-wins register   one value, newest write wins
//	Body   sequence CRDT               characters, inserts and deletes
//	Tags   observed-remove set         add and remove, add wins on a tie
//	Views  PN counter                  increments and decrements
type Document struct {
	Replica string    `json:"replica"`
	Clock   uint64    `json:"clock"`
	Title   LWW       `json:"title"`
	Body    RGA       `json:"body"`
	Tags    ORSet     `json:"tags"`
	Views   PNCounter `json:"views"`
}

func NewDocument(replica string) *Document {
	return &Document{
		Replica: replica,
		Body:    RGA{},
		Tags:    *NewORSet(),
		Views:   *NewPNCounter(),
	}
}

// tick moves this replica's clock forward and returns a stamp that is unique to
// it, which is what makes every write from one replica totally ordered.
func (d *Document) tick() Stamp {
	d.Clock++
	return Stamp{Time: d.Clock, Node: d.Replica}
}

// nextID reserves a run of seq numbers for one insert.
func (d *Document) nextID(n int) ID {
	id := ID{Node: d.Replica, Seq: d.Clock + 1}
	d.Clock += uint64(n)
	if d.Clock < id.Seq {
		d.Clock = id.Seq
	}
	return id
}

func (d *Document) SetTitle(title string) bool {
	return d.Title.Set(title, d.tick())
}

func (d *Document) InsertText(index int, text string) error {
	if text == "" {
		return nil
	}
	chars := splitChars(text)
	id := d.nextID(len(chars))
	_, err := d.Body.InsertAt(index, text, id)
	return err
}

func (d *Document) DeleteText(index int) error {
	d.Clock++
	return d.Body.DeleteAt(index)
}

func (d *Document) AddTag(tag string) {
	d.Tags.Add(tag, d.tick().String())
}

func (d *Document) RemoveTag(tag string) int {
	d.Clock++
	return d.Tags.Remove(tag)
}

func (d *Document) IncrementViews(delta int64) {
	d.Clock++
	d.Views.Increment(d.Replica, delta)
}

// Merge folds another replica's state into this one. Every field merge is
// commutative, associative and idempotent, so the result does not depend on
// which order states arrive in or how often the same state is applied.
func (d *Document) Merge(o *Document) {
	if o == nil {
		return
	}
	if o.Clock > d.Clock {
		d.Clock = o.Clock
	}
	d.Title = d.Title.Merge(o.Title)
	d.Body.Merge(&o.Body)
	d.Tags.Merge(&o.Tags)
	d.Views.Merge(&o.Views)
}

// Equal reports whether two replicas hold the same state. It compares the
// rendered view and the full state, because two replicas can look the same and
// still differ in tombstones or unseen adds.
func (d *Document) Equal(o *Document) bool {
	if d.Title.Value != o.Title.Value {
		return false
	}
	if d.Body.String() != o.Body.String() {
		return false
	}
	if strings.Join(d.Tags.Elements(), ",") != strings.Join(o.Tags.Elements(), ",") {
		return false
	}
	if d.Views.Value() != o.Views.Value() {
		return false
	}
	return len(d.Body.Elements) == len(o.Body.Elements)
}

// State serialises the whole document, including tombstones and unseen tags, so
// it can be sent to another replica or written to a file.
func (d *Document) State() ([]byte, error) {
	return json.Marshal(d)
}

func LoadDocument(data []byte) (*Document, error) {
	var d Document
	if err := json.Unmarshal(data, &d); err != nil {
		return nil, fmt.Errorf("loading document: %w", err)
	}
	d.Body.reindex()
	d.Tags.ensure()
	d.Views.ensure()
	return &d, nil
}

// Summary is what a person reads: the note as it currently looks.
func (d *Document) Summary() string {
	var b strings.Builder
	fmt.Fprintf(&b, "replica   %s (clock %d)\n", d.Replica, d.Clock)
	fmt.Fprintf(&b, "title     %q\n", d.Title.Value)
	fmt.Fprintf(&b, "body      %q\n", d.Body.String())
	fmt.Fprintf(&b, "tags      %v\n", d.Tags.Elements())
	fmt.Fprintf(&b, "views     %d\n", d.Views.Value())
	fmt.Fprintf(&b, "elements  %d (%d deleted)\n", len(d.Body.Elements), len(d.Body.Elements)-d.Body.visibleLen())
	return b.String()
}

// Digest is a short stable fingerprint of the visible state, used by the
// convergence check to compare replicas without printing everything.
func (d *Document) Digest() string {
	tags := d.Tags.Elements()
	sort.Strings(tags)
	return fmt.Sprintf("title=%q body=%q tags=%s views=%d",
		d.Title.Value, d.Body.String(), strings.Join(tags, "|"), d.Views.Value())
}
