package main

import (
	"fmt"
	"math/rand"
	"time"
)

// Simulation is one run of the convergence check: several replicas make random
// edits, sometimes merge partially in random directions, and at the end every
// replica merges with every other. If the CRDTs are correct, all of them hold
// the same state at that point.
type Simulation struct {
	Replicas  int
	Ops       int
	Seed      int64
	Applied   int
	Merges    int
	Converged bool
	Digest    string
	Elapsed   time.Duration
}

var sampleWords = []string{"crdt", "merge", "replica", "note", "text", "sync", "state", "order"}
var sampleTags = []string{"work", "idea", "todo", "urgent", "later"}

// RunSimulation drives the replicas. Every operation goes to one replica only,
// so the replicas genuinely diverge between merges.
func RunSimulation(replicas, ops int, seed int64) (*Simulation, error) {
	if replicas < 2 {
		return nil, fmt.Errorf("a convergence check needs at least two replicas")
	}
	start := time.Now()
	rng := rand.New(rand.NewSource(seed))
	docs := make([]*Document, replicas)
	for i := range docs {
		docs[i] = NewDocument(fmt.Sprintf("r%d", i))
	}
	sim := &Simulation{Replicas: replicas, Ops: ops, Seed: seed}

	for i := 0; i < ops; i++ {
		d := docs[rng.Intn(replicas)]
		switch rng.Intn(10) {
		case 0:
			d.SetTitle(sampleWords[rng.Intn(len(sampleWords))] + " note")
		case 1, 2, 3, 4:
			text := sampleWords[rng.Intn(len(sampleWords))] + " "
			index := rng.Intn(d.Body.visibleLen() + 1)
			if err := d.InsertText(index, text); err == nil {
				sim.Applied++
			}
		case 5, 6:
			if n := d.Body.visibleLen(); n > 0 {
				if err := d.DeleteText(rng.Intn(n)); err == nil {
					sim.Applied++
				}
			}
		case 7:
			d.AddTag(sampleTags[rng.Intn(len(sampleTags))])
			sim.Applied++
		case 8:
			if rng.Intn(2) == 0 {
				d.RemoveTag(sampleTags[rng.Intn(len(sampleTags))])
			} else {
				d.IncrementViews(1)
			}
			sim.Applied++
		case 9:
			// A partial, one-directional merge, the way gossip actually works.
			from := rng.Intn(replicas)
			to := rng.Intn(replicas)
			if from != to {
				docs[to].Merge(docs[from])
				sim.Merges++
			}
		}
	}

	// Everyone hears from everyone, twice, in opposite orders. A correct CRDT
	// gives the same answer either way, so the second pass should change
	// nothing; if it does, merge is not idempotent.
	for i := 0; i < replicas; i++ {
		for j := 0; j < replicas; j++ {
			if i != j {
				docs[i].Merge(docs[j])
				sim.Merges++
			}
		}
	}
	for i := replicas - 1; i >= 0; i-- {
		for j := replicas - 1; j >= 0; j-- {
			if i != j {
				docs[i].Merge(docs[j])
				sim.Merges++
			}
		}
	}

	sim.Converged = true
	sim.Digest = docs[0].Digest()
	for i := 1; i < replicas; i++ {
		if !docs[0].Equal(docs[i]) {
			sim.Converged = false
			return sim, fmt.Errorf("replica r%d did not converge with r0:\n  r0 %s\n  r%d %s",
				i, docs[0].Digest(), i, docs[i].Digest())
		}
	}
	sim.Elapsed = time.Since(start)
	return sim, nil
}
