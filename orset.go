package main

import "sort"

// ORSet is an observed-remove set. Every Add gives the element a unique tag;
// a Remove only tombstones the tags it has actually seen. That makes the set
// add-wins: if one replica adds an element while another concurrently removes
// it, the add survives, because the removal never saw the new tag.
type ORSet struct {
	Adds    map[string][]string `json:"adds"`
	Removed map[string]bool     `json:"removed"`
}

func NewORSet() *ORSet {
	return &ORSet{Adds: map[string][]string{}, Removed: map[string]bool{}}
}

func (s *ORSet) ensure() {
	if s.Adds == nil {
		s.Adds = map[string][]string{}
	}
	if s.Removed == nil {
		s.Removed = map[string]bool{}
	}
}

// Add records a tag for an element. The tag must be unique to this add.
func (s *ORSet) Add(element, tag string) {
	s.ensure()
	for _, existing := range s.Adds[element] {
		if existing == tag {
			return
		}
	}
	s.Adds[element] = append(s.Adds[element], tag)
}

// Remove tombstones every tag this replica currently knows for the element and
// returns how many it removed. Zero means the element was already gone, or was
// never seen here.
func (s *ORSet) Remove(element string) int {
	s.ensure()
	n := 0
	for _, tag := range s.Adds[element] {
		if !s.Removed[tag] {
			s.Removed[tag] = true
			n++
		}
	}
	return n
}

// Contains is true when at least one of the element's tags has not been
// removed.
func (s *ORSet) Contains(element string) bool {
	for _, tag := range s.Adds[element] {
		if !s.Removed[tag] {
			return true
		}
	}
	return false
}

// Elements lists the live elements in sorted order, so output is stable.
func (s *ORSet) Elements() []string {
	var out []string
	for element := range s.Adds {
		if s.Contains(element) {
			out = append(out, element)
		}
	}
	sort.Strings(out)
	return out
}

// Merge unions the adds and the tombstones. Union is commutative, associative
// and idempotent, which is why any two replicas converge whatever order their
// states arrive in.
func (s *ORSet) Merge(o *ORSet) {
	if o == nil {
		return
	}
	s.ensure()
	for element, tags := range o.Adds {
		for _, tag := range tags {
			s.Add(element, tag)
		}
	}
	for tag, removed := range o.Removed {
		if removed {
			s.Removed[tag] = true
		}
	}
}
