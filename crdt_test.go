package main

import (
	"testing"
)

func TestLWWLastWriterWins(t *testing.T) {
	var l LWW
	if !l.Set("first", Stamp{Time: 1, Node: "a"}) {
		t.Fatal("the first write was rejected")
	}
	if !l.Set("second", Stamp{Time: 2, Node: "a"}) {
		t.Fatal("a newer write was rejected")
	}
	if l.Value != "second" {
		t.Errorf("value = %q, want second", l.Value)
	}
}

func TestLWWRejectsStaleWrite(t *testing.T) {
	var l LWW
	l.Set("new", Stamp{Time: 5, Node: "a"})
	if l.Set("old", Stamp{Time: 4, Node: "z"}) {
		t.Error("a stale write was applied, which would undo a newer one")
	}
	if l.Value != "new" {
		t.Errorf("value = %q, want new", l.Value)
	}
}

func TestLWWConcurrentWritesPickSameWinner(t *testing.T) {
	// Same clock, different replicas: the node name breaks the tie, and both
	// replicas must pick the same side.
	var a, b LWW
	a.Set("from-a", Stamp{Time: 7, Node: "a"})
	b.Set("from-b", Stamp{Time: 7, Node: "b"})
	if got, want := a.Merge(b).Value, b.Merge(a).Value; got != want {
		t.Errorf("merge is not commutative: %q vs %q", got, want)
	}
	if a.Merge(b).Value != "from-b" {
		t.Errorf("tie was broken towards %q, want from-b (b > a)", a.Merge(b).Value)
	}
}

func TestPNCounterIncrementsAndDecrements(t *testing.T) {
	c := NewPNCounter()
	c.Increment("a", 3)
	c.Increment("a", -1)
	c.Increment("b", 5)
	if got := c.Value(); got != 7 {
		t.Errorf("value = %d, want 7", got)
	}
}

func TestPNCounterMergeTakesPerReplicaMax(t *testing.T) {
	a := NewPNCounter()
	b := NewPNCounter()
	a.Increment("a", 3)
	b.Increment("a", 5) // b has seen more of a's increments
	b.Increment("b", 2)
	a.Merge(b)
	if got := a.Value(); got != 7 {
		t.Errorf("value = %d, want 7 (a's slot maxed at 5, plus b's 2)", got)
	}
	b.Merge(a)
	if a.Value() != b.Value() {
		t.Errorf("counter did not converge: %d vs %d", a.Value(), b.Value())
	}
}

func TestPNCounterCanGoNegative(t *testing.T) {
	c := NewPNCounter()
	c.Increment("a", -4)
	if got := c.Value(); got != -4 {
		t.Errorf("value = %d, want -4", got)
	}
}

func TestORSetAddAndRemove(t *testing.T) {
	s := NewORSet()
	s.Add("apple", "a:1")
	s.Add("pear", "a:2")
	if !s.Contains("apple") || !s.Contains("pear") {
		t.Fatal("added elements are missing")
	}
	if n := s.Remove("apple"); n != 1 {
		t.Errorf("removed %d tags, want 1", n)
	}
	if s.Contains("apple") {
		t.Error("removed element is still present")
	}
	if !s.Contains("pear") {
		t.Error("removing one element removed another")
	}
}

// The case that separates an observed-remove set from a naive one: one replica
// removes an element it has seen, while another concurrently adds it again.
// The add must win, because the removal never saw the new tag.
func TestORSetAddWinsOnConcurrentRemove(t *testing.T) {
	a := NewORSet()
	b := NewORSet()
	a.Add("task", "a:1")
	b.Merge(a) // b has seen the original add

	b.Remove("task")     // b removes what it has seen
	a.Add("task", "a:2") // a adds again, concurrently

	a.Merge(b)
	b.Merge(a)
	if !a.Contains("task") || !b.Contains("task") {
		t.Error("the concurrent add was lost, so the set is not add-wins")
	}
}

func TestORSetMergeConverges(t *testing.T) {
	a := NewORSet()
	b := NewORSet()
	a.Add("x", "a:1")
	b.Add("y", "b:1")
	b.Remove("y")
	a.Merge(b)
	b.Merge(a)
	if len(a.Elements()) != len(b.Elements()) {
		t.Errorf("sets disagree after merging: %v vs %v", a.Elements(), b.Elements())
	}
}

func TestRGAInsertAndRender(t *testing.T) {
	var r RGA
	if _, err := r.InsertAt(0, "hello", ID{Node: "a", Seq: 1}); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if got := r.String(); got != "hello" {
		t.Errorf("text = %q, want hello", got)
	}
	if _, err := r.InsertAt(5, " world", ID{Node: "a", Seq: 6}); err != nil {
		t.Fatalf("insert at end: %v", err)
	}
	if got := r.String(); got != "hello world" {
		t.Errorf("text = %q, want hello world", got)
	}
	if _, err := r.InsertAt(0, ">", ID{Node: "a", Seq: 100}); err != nil {
		t.Fatalf("insert at start: %v", err)
	}
	if got := r.String(); got != ">hello world" {
		t.Errorf("text = %q, want >hello world", got)
	}
}

func TestRGADeleteLeavesTombstone(t *testing.T) {
	var r RGA
	r.InsertAt(0, "abc", ID{Node: "a", Seq: 1})
	if err := r.DeleteAt(1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := r.String(); got != "ac" {
		t.Errorf("text = %q, want ac", got)
	}
	if len(r.Elements) != 3 {
		t.Errorf("%d elements kept, want 3: the deleted character must stay as a tombstone", len(r.Elements))
	}
}

func TestRGADeleteOutOfRange(t *testing.T) {
	var r RGA
	r.InsertAt(0, "ab", ID{Node: "a", Seq: 1})
	if err := r.DeleteAt(5); err == nil {
		t.Error("deleting past the end was allowed")
	}
	if _, err := r.InsertAt(9, "x", ID{Node: "a", Seq: 50}); err == nil {
		t.Error("inserting past the end was allowed")
	}
}

func TestRGAConcurrentInsertConverges(t *testing.T) {
	a := NewDocument("a")
	b := NewDocument("b")
	a.InsertText(0, "shared")
	b.Merge(a)
	// Both now append at the same anchor, each on its own copy.
	a.InsertText(6, " A")
	b.InsertText(6, " B")

	a.Merge(b)
	b.Merge(a)
	if a.Body.String() != b.Body.String() {
		t.Fatalf("concurrent inserts diverged: %q vs %q", a.Body.String(), b.Body.String())
	}
	if len(a.Body.String()) != len("shared A B") {
		t.Errorf("text = %q, want both inserts kept", a.Body.String())
	}
}

func TestRGAMergeIsIdempotent(t *testing.T) {
	a := NewDocument("a")
	b := NewDocument("b")
	a.InsertText(0, "abc")
	b.InsertText(0, "xyz")
	a.Merge(b)
	first := a.Body.String()
	a.Merge(b)
	a.Merge(b)
	if a.Body.String() != first {
		t.Errorf("merging the same state twice changed the text: %q then %q", first, a.Body.String())
	}
}

func TestRGAMultiByteCharacters(t *testing.T) {
	var r RGA
	r.InsertAt(0, "héllo", ID{Node: "a", Seq: 1})
	if got := r.String(); got != "héllo" {
		t.Errorf("text = %q, want héllo", got)
	}
	if err := r.DeleteAt(1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if got := r.String(); got != "hllo" {
		t.Errorf("text = %q, want hllo", got)
	}
}

func TestDocumentConcurrentEditsConverge(t *testing.T) {
	a := NewDocument("a")
	b := NewDocument("b")
	a.SetTitle("plan")
	a.InsertText(0, "ship it")
	a.AddTag("work")
	a.IncrementViews(1)

	b.SetTitle("plan v2")
	b.AddTag("urgent")
	b.IncrementViews(2)
	b.Merge(a) // b sees a's state, a never sees b's

	a.Merge(b)
	if !a.Equal(b) {
		t.Fatalf("documents did not converge:\n%s\n%s", a.Digest(), b.Digest())
	}
	if a.Title.Value != "plan v2" {
		t.Errorf("title = %q, want plan v2", a.Title.Value)
	}
	if a.Views.Value() != 3 {
		t.Errorf("views = %d, want 3", a.Views.Value())
	}
	if len(a.Tags.Elements()) != 2 {
		t.Errorf("tags = %v, want both work and urgent", a.Tags.Elements())
	}
}

func TestDocumentStateRoundTrip(t *testing.T) {
	d := NewDocument("a")
	d.SetTitle("note")
	d.InsertText(0, "hello")
	d.DeleteText(0)
	d.AddTag("x")
	d.IncrementViews(2)

	data, err := d.State()
	if err != nil {
		t.Fatalf("state: %v", err)
	}
	back, err := LoadDocument(data)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if !back.Equal(d) {
		t.Errorf("a document changed when written and read back:\n%s\n%s", d.Digest(), back.Digest())
	}
	if back.Body.String() != "ello" {
		t.Errorf("text = %q, want ello", back.Body.String())
	}
	if len(back.Body.Elements) != len(d.Body.Elements) {
		t.Errorf("tombstones were lost: %d elements vs %d", len(back.Body.Elements), len(d.Body.Elements))
	}
}

func TestMergeIsCommutative(t *testing.T) {
	a := NewDocument("a")
	b := NewDocument("b")
	a.SetTitle("from a")
	a.InsertText(0, "aaa")
	b.SetTitle("from b")
	b.InsertText(0, "bbb")
	a.AddTag("one")

	left := clone(a)
	left.Merge(b)
	right := clone(b)
	right.Merge(a)
	if left.Digest() != right.Digest() {
		t.Errorf("merge order changed the result:\n%s\n%s", left.Digest(), right.Digest())
	}
}

func TestMergeIsAssociative(t *testing.T) {
	a := NewDocument("a")
	b := NewDocument("b")
	c := NewDocument("c")
	a.SetTitle("a")
	b.SetTitle("b")
	c.SetTitle("c")
	a.InsertText(0, "one")
	b.InsertText(0, "two")
	c.InsertText(0, "three")

	// (a + b) + c
	ab := clone(a)
	ab.Merge(b)
	ab.Merge(c)

	// a + (b + c)
	bc := clone(b)
	bc.Merge(c)
	ac := clone(a)
	ac.Merge(bc)

	if ab.Digest() != ac.Digest() {
		t.Errorf("grouping changed the result:\n%s\n%s", ab.Digest(), ac.Digest())
	}
}

// The whole point of the library: many replicas, random edits, random partial
// merges, and every replica still ends up identical.
func TestConvergenceAcrossSeeds(t *testing.T) {
	for seed := int64(1); seed <= 40; seed++ {
		sim, err := RunSimulation(5, 300, seed)
		if err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if !sim.Converged {
			t.Fatalf("seed %d did not converge", seed)
		}
	}
}

func TestConvergenceWithManyReplicas(t *testing.T) {
	for seed := int64(1); seed <= 5; seed++ {
		if _, err := RunSimulation(12, 400, seed); err != nil {
			t.Fatalf("seed %d with 12 replicas: %v", seed, err)
		}
	}
}

func TestSimulationNeedsTwoReplicas(t *testing.T) {
	if _, err := RunSimulation(1, 10, 1); err == nil {
		t.Error("a one replica convergence check was allowed")
	}
}

func TestParseID(t *testing.T) {
	id, err := ParseID("node:42")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if id.Node != "node" || id.Seq != 42 {
		t.Errorf("id = %+v, want node:42", id)
	}
	if _, err := ParseID("nocolon"); err == nil {
		t.Error("an id without a colon was accepted")
	}
	if _, err := ParseID("node:notanumber"); err == nil {
		t.Error("an id with a non-numeric sequence was accepted")
	}
}
