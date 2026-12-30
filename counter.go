package main

// PNCounter is a counter that can go up and down, built from one grow-only
// counter per replica. Each replica only ever touches its own slot, so merging
// is a per-slot maximum and no coordination is needed. Decrements live in a
// second set of slots, so the value can never go below what the decrements
// actually saw.
type PNCounter struct {
	Pos map[string]int64 `json:"pos"`
	Neg map[string]int64 `json:"neg"`
}

func NewPNCounter() *PNCounter {
	return &PNCounter{Pos: map[string]int64{}, Neg: map[string]int64{}}
}

func (c *PNCounter) ensure() {
	if c.Pos == nil {
		c.Pos = map[string]int64{}
	}
	if c.Neg == nil {
		c.Neg = map[string]int64{}
	}
}

// Increment adds delta on behalf of one replica. A negative delta goes into
// that replica's decrement slot as a positive number.
func (c *PNCounter) Increment(node string, delta int64) {
	c.ensure()
	if delta >= 0 {
		c.Pos[node] += delta
		return
	}
	c.Neg[node] += -delta
}

// Value is the sum of every replica's increments minus every decrement.
func (c *PNCounter) Value() int64 {
	var v int64
	for _, n := range c.Pos {
		v += n
	}
	for _, n := range c.Neg {
		v -= n
	}
	return v
}

// Merge keeps the larger slot for every replica. Slots only grow, so max is
// both correct and enough: nothing is lost by taking it.
func (c *PNCounter) Merge(o *PNCounter) {
	if o == nil {
		return
	}
	c.ensure()
	for node, v := range o.Pos {
		if v > c.Pos[node] {
			c.Pos[node] = v
		}
	}
	for node, v := range o.Neg {
		if v > c.Neg[node] {
			c.Neg[node] = v
		}
	}
}
