# mini-crdt

A small library of state-based CRDTs in Go, plus a command line that shows them
converging. Two replicas edit the same note while offline, exchange what they
have in any order, and end up with the same note. No server decides who wins and
no locking is involved.

The point of the project is the merge rule. Every data type here can be merged
with any other copy of itself, in any order, any number of times, and the result
is the same: the merge is **commutative**, **associative** and **idempotent**.
That is what makes it safe to sync over a flaky network that delivers things
twice, late, or out of order.

```
$ ./mini-crdt demo
round one: both replicas edited the same note while offline

--- alice
replica   alice (clock 17)
title     "release plan"
body      "ship on friday"
tags      [work]
views     1
elements  14 (0 deleted)
--- bob
replica   bob (clock 4)
title     "release plan v2"
body      ""
tags      [urgent]
views     2
elements  0 (0 deleted)
--- alice after merging bob
title     "release plan v2"
body      "ship on friday"
tags      [urgent work]
views     3
...
converged after round one: true

round two: both appended to the same spot, and each deleted a character

--- alice
body      "ip on friday (bob) (alice)"
elements  28 (2 deleted)
--- bob
body      "ip on friday (bob) (alice)"
converged: true
idempotent: true
```

## What it does

A note is built out of four CRDTs, one per kind of edit:

| field | type | what it does |
| --- | --- | --- |
| `title` | last-writer-wins register | one value, the write with the largest stamp wins |
| `body` | sequence CRDT (RGA) | characters, inserts and deletes, no renumbering |
| `tags` | observed-remove set | add and remove, and an add wins over a concurrent remove |
| `views` | PN counter | increments and decrements, one slot per replica |

Each one merges by its own rule, and the document merges because every part of
it does.

## How it works

**Stamps and ids.** Every write carries a stamp of `{logical time, replica}`.
Time orders most writes; when two writes are concurrent the replica name breaks
the tie, so every replica makes the same choice. Sequence elements get an id of
`{replica, sequence}`, which is unique without asking anyone.

**Last-writer-wins register.** One value and one stamp. Merging keeps the larger
stamp. A write that arrives late with an older stamp is rejected, which is what
stops a delayed packet from undoing a newer edit.

**PN counter.** A grow-only counter per replica for increments, and a second one
for decrements. A replica only ever touches its own slot, so merging is a
per-slot maximum. The value is the sum of the increment slots minus the sum of
the decrement slots, and it can go below zero, which is the honest answer for a
counter that has seen more decrements than increments.

**Observed-remove set.** Every add gives the element a unique tag. A remove only
tombstones the tags that replica has actually seen. That makes the set add-wins:
if one replica removes an element while another adds it again, the new add
survives, because the removal never saw its tag. A naive set that just stores
"removed: true" loses that add.

**Sequence CRDT.** Every character is an element with an id and a pointer to the
element it was inserted after. Elements are never moved and never renumbered;
deleting sets a tombstone instead of removing the element, so later inserts that
point at a deleted character still find their place. To render, the elements are
grouped by what they were inserted after and the tree is walked in order, with
concurrent siblings ordered by id. Because the set of elements and their
anchors only ever grows, two replicas that have seen the same elements render
the same text.

**Merging a document** merges each field: the larger stamp for the title, the
union of elements and tombstones for the body, the union of tags and removals
for the set, and per-slot maxima for the counter. All four are commutative,
associative and idempotent, so the document is too.

## Key files

| file | what is in it |
| --- | --- |
| `clock.go` | stamps, element ids, the total order over them |
| `lww.go` | last-writer-wins register |
| `counter.go` | PN counter |
| `orset.go` | observed-remove set |
| `rga.go` | the sequence CRDT for text |
| `doc.go` | the note, its operations, merge, JSON state |
| `sim.go` | the convergence simulation used by the tests and the CLI |
| `main.go` | `demo`, `converge`, `merge` |
| `crdt_test.go` | 23 tests: each type, the merge properties, and the simulation |

## How to run

```sh
go build -o mini-crdt .

./mini-crdt demo                                  # two replicas, two rounds, merge both ways
./mini-crdt converge                              # 5 replicas, 2000 random operations
./mini-crdt converge -replicas 8 -ops 5000 -seed 42
./mini-crdt converge -rounds 50 -json             # many seeds, machine readable
./mini-crdt merge state-a.json state-b.json       # merge saved replica states
```

`converge` runs the whole thing as a check: replicas make random edits, some
operations are one-directional partial merges the way gossip actually works, and
at the end every replica merges with every other twice, in opposite orders. If
the replicas differ at that point it prints both states and exits non-zero.

```
$ ./mini-crdt converge -replicas 6 -ops 3000 -rounds 20
seed 1    replicas 6 ops 3000 applied 2411 merges 291 -> converged in 1.9s
seed 2    replicas 6 ops 3000 applied 2380 merges 305 -> converged in 1.9s
...
all 20 seeds converged
```

## What the tests check

23 tests. The interesting ones are not the per-type happy paths, they are the
merge properties and the cases where two replicas act at the same moment:

* `TestMergeIsCommutative` and `TestMergeIsAssociative` merge the same three
  documents in different orders and groupings and require identical state.
* `TestRGAMergeIsIdempotent` applies the same state three times and requires the
  text not to change.
* `TestORSetAddWinsOnConcurrentRemove` is the case a naive set gets wrong: one
  replica removes an element it has seen while another adds it again. The add
  must survive.
* `TestRGAConcurrentInsertConverges` has both replicas insert at the same anchor
  and requires both inserts to be kept, in the same order on both sides.
* `TestConvergenceAcrossSeeds` runs the simulation over 40 seeds, five replicas
  and 300 operations each; `TestConvergenceWithManyReplicas` does it with twelve
  replicas. Every replica must be identical at the end.
* `TestRGADeleteLeavesTombstone` checks that a deleted character stays in the
  element list, because dropping it would break inserts that point at it.
* `TestDocumentStateRoundTrip` writes a document to JSON and reads it back,
  tombstones included, and requires the same state.

## Limits, honestly

* **The text converges, it does not merge into something readable.** Two people
  typing at the same position produce both texts, one after the other, in an
  order decided by element id. That is what a CRDT can promise without a server
  to sequence edits. `(bob) (alice)` in the demo is that rule at work, not a bug.
* **State-based, not operation-based.** Whole documents are exchanged and
  merged, which is simple and robust but sends more data than sending only the
  operations. There is no delta compression.
* **Tombstones grow forever.** Deleted characters stay in the state so that
  concurrent inserts still find their anchors. A real editor garbage-collects
  them once every replica has seen the deletion, which needs a causal
  stability check that this library does not have.
* **No persistence beyond JSON.** `State()` and `LoadDocument()` are the whole
  storage story.
* **Insert is O(n) per character** because the render walk rebuilds the child
  index on every call, so very large documents get slow. Measured: 3000
  operations across 6 replicas take about 1.9 seconds per round.

## What I learned

A CRDT is not one clever trick, it is a set of small rules that each have to
hold on their own: a total order over writes, unique ids without coordination,
tombstones instead of removals, and a merge that only ever grows. Get one of
them wrong and the failure is not a crash, it is two replicas that quietly
disagree, which is worse. The three merge properties are easy to state and easy
to break, so the tests here are written to check the properties directly rather
than to check one expected output.

The other lesson is about anchors. My first instinct was to insert at an index,
but an index is meaningless on another replica that has seen different edits.
Inserting after an element id is what makes concurrent editing work, and it is
why a deleted character has to stay in the list as a tombstone: something else
may be anchored to it.

## AI assistance

Built with an AI assistant (Claude, through Instinct) doing the implementation,
the tests and this README, working from a request for a bigger interview-worthy
project. The design, the code and its limits are described above; read it as
assisted work rather than hand-written code.
