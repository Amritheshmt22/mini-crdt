// mini-crdt is a small library of state-based CRDTs plus a command line that
// shows them converging. Two replicas edit the same note without talking to
// each other, then merge; whatever order the merges happen in, both end up
// with the same note.
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const usage = `mini-crdt - state-based CRDTs for a shared note

usage:
  mini-crdt demo                     two replicas edit offline, then merge both ways
  mini-crdt converge [flags]         run the convergence check
  mini-crdt merge <file> <file> ...  merge saved replica states and print the result

flags for converge:
  -replicas <n>   number of replicas (default 5)
  -ops <n>        operations per run (default 2000)
  -seed <n>       random seed, so a run can be repeated exactly
  -rounds <n>     how many seeds to try (default 1)
  -json           print the result as JSON
`

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		fmt.Print(usage)
		os.Exit(2)
	}
	switch args[0] {
	case "demo":
		runDemo()
	case "converge":
		runConverge(args[1:])
	case "merge":
		runMerge(args[1:])
	case "-h", "--help", "help":
		fmt.Print(usage)
	default:
		fmt.Fprintf(os.Stderr, "mini-crdt: unknown command %q\n\n%s", args[0], usage)
		os.Exit(2)
	}
}

// runDemo tells the story in two rounds. First the two replicas edit the same
// note while offline, so they genuinely disagree. Then they merge, and both
// insert at the end of the shared text at the same moment, which is the case
// that would lose or duplicate text in a naive implementation.
func runDemo() {
	a := NewDocument("alice")
	b := NewDocument("bob")

	// Round one: offline, no shared state.
	a.SetTitle("release plan")
	a.InsertText(0, "ship on friday")
	a.AddTag("work")
	a.IncrementViews(1)

	b.SetTitle("release plan v2")
	b.AddTag("urgent")
	b.IncrementViews(1)
	b.IncrementViews(1)

	fmt.Println("round one: both replicas edited the same note while offline")
	fmt.Println()
	fmt.Println("--- alice")
	fmt.Print(a.Summary())
	fmt.Println("--- bob")
	fmt.Print(b.Summary())

	mergedA := clone(a)
	mergedA.Merge(b)
	mergedB := clone(b)
	mergedB.Merge(a)
	fmt.Println("--- alice after merging bob")
	fmt.Print(mergedA.Summary())
	fmt.Println("--- bob after merging alice")
	fmt.Print(mergedB.Summary())
	fmt.Printf("converged after round one: %v\n", mergedA.Equal(mergedB))

	// Round two: both replicas now hold the same text and append to it at the
	// same moment, and each deletes one character the other can see.
	at := len(mergedA.Body.String())
	mergedA.InsertText(at, " (alice)")
	mergedB.InsertText(at, " (bob)")
	if err := mergedA.DeleteText(0); err != nil {
		fmt.Fprintf(os.Stderr, "delete: %v\n", err)
	}
	if err := mergedB.DeleteText(1); err != nil {
		fmt.Fprintf(os.Stderr, "delete: %v\n", err)
	}

	fmt.Println()
	fmt.Println("round two: both appended to the same spot, and each deleted a character")
	fmt.Println()
	finalA := clone(mergedA)
	finalA.Merge(mergedB)
	finalB := clone(mergedB)
	finalB.Merge(mergedA)
	fmt.Println("--- alice")
	fmt.Print(finalA.Summary())
	fmt.Println("--- bob")
	fmt.Print(finalB.Summary())
	fmt.Printf("converged: %v\n", finalA.Equal(finalB))
	fmt.Printf("digest:    %s\n", shortDigest(finalA.Digest()))

	// Applying the same states again must change nothing: merge is idempotent.
	again := clone(finalA)
	again.Merge(mergedB)
	again.Merge(mergedA)
	fmt.Printf("idempotent: %v\n", again.Equal(finalA))
}

func runConverge(args []string) {
	replicas, ops, rounds := 5, 2000, 1
	seed := int64(1)
	asJSON := false
	for i := 0; i < len(args); i++ {
		name, value, hasValue := strings.Cut(args[i], "=")
		next := func() string {
			if hasValue {
				return value
			}
			if i+1 < len(args) {
				i++
				return args[i]
			}
			fail(name + " needs a value")
			return ""
		}
		switch name {
		case "-replicas", "--replicas":
			replicas = atoi(next())
		case "-ops", "--ops":
			ops = atoi(next())
		case "-seed", "--seed":
			seed = int64(atoi(next()))
		case "-rounds", "--rounds":
			rounds = atoi(next())
		case "-json", "--json":
			asJSON = true
		default:
			fail("unknown flag " + name)
		}
	}

	results := make([]*Simulation, 0, rounds)
	for r := 0; r < rounds; r++ {
		sim, err := RunSimulation(replicas, ops, seed+int64(r))
		if err != nil {
			fmt.Fprintf(os.Stderr, "seed %d did NOT converge: %v\n", seed+int64(r), err)
			os.Exit(1)
		}
		results = append(results, sim)
		if !asJSON {
			fmt.Printf("seed %-4d replicas %d ops %d applied %d merges %d -> converged in %s\n",
				sim.Seed, sim.Replicas, sim.Ops, sim.Applied, sim.Merges, sim.Elapsed.Round(100000))
		}
	}

	if asJSON {
		out := map[string]any{"runs": results}
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(out)
		return
	}
	if rounds > 1 {
		fmt.Printf("\nall %d seeds converged\n", rounds)
	}
	fmt.Printf("final state: %s\n", shortDigest(results[len(results)-1].Digest))
}

func runMerge(args []string) {
	if len(args) < 2 {
		fail("merge needs at least two state files")
	}
	var merged *Document
	for _, path := range args {
		data, err := os.ReadFile(path)
		if err != nil {
			fail(fmt.Sprintf("reading %s: %v", path, err))
		}
		doc, err := LoadDocument(data)
		if err != nil {
			fail(fmt.Sprintf("%s: %v", path, err))
		}
		if merged == nil {
			merged = doc
			continue
		}
		merged.Merge(doc)
	}
	fmt.Print(merged.Summary())
}

// clone copies a document through its serialised state, so the copy is exact.
func clone(d *Document) *Document {
	data, err := d.State()
	if err != nil {
		fail("serialising: " + err.Error())
	}
	out, err := LoadDocument(data)
	if err != nil {
		fail("loading: " + err.Error())
	}
	return out
}

// shortDigest keeps the command line readable: a long body is summarised by
// its length and its first few characters.
func shortDigest(d string) string {
	if len(d) <= 150 {
		return d
	}
	return d[:150] + fmt.Sprintf("... (%d chars)", len(d))
}

func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		fail("expected a number, got " + s)
	}
	return n
}

func fail(msg string) {
	fmt.Fprintf(os.Stderr, "mini-crdt: %s\n", msg)
	os.Exit(2)
}
