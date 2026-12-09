package graph_test

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

func TestAnalyzerCycleMembership(t *testing.T) {
	in := fixtureInput(t, "empty")
	for _, id := range []contract.ID{"a", "b", "c", "d", "self", "tail", "terminal"} {
		state := contract.StateUnstarted
		if id == "terminal" {
			state = contract.StateCompleted
		}
		in.Issues = append(in.Issues, testIssue(id, state))
	}
	// Chords inside an SCC belong to its explanation; incoming, outgoing and
	// inter-component links do not. Terminal nodes still take part in cycles.
	pairs := [][2]contract.ID{{"a", "b"}, {"b", "c"}, {"c", "a"}, {"a", "c"}, {"c", "d"}, {"d", "terminal"}, {"terminal", "d"}, {"self", "self"}, {"self", "a"}, {"terminal", "tail"}}
	for i, pair := range pairs {
		in.Relations = append(in.Relations, relation(contract.ID(fmt.Sprint("r", i)), pair[0], pair[1], contract.Relations))
	}
	g := build(t, in)
	got := analyze(t, g, in.Review)
	want := []contract.Cycle{
		{NodeIDs: []contract.ID{"a", "b", "c"}, EdgeIDs: []string{"a->b", "a->c", "b->c", "c->a"}},
		{NodeIDs: []contract.ID{"d", "terminal"}, EdgeIDs: []string{"d->terminal", "terminal->d"}},
		{NodeIDs: []contract.ID{"self"}, EdgeIDs: []string{"self->self"}},
	}
	if !reflect.DeepEqual(got.Cycles, want) || !reflect.DeepEqual(got.Edges, g.Edges) {
		t.Fatalf("cycle explanation lost or direction changed: %+v", got)
	}
	// Incomplete data must not hide cycles already observed.
	g.Meta.Completeness.Relations = false
	partial := analyze(t, g, in.Review)
	if !reflect.DeepEqual(partial.Cycles, want) {
		t.Fatal("partial graph lost observed cycle evidence")
	}
}

func TestAnalyzerTerminalCycles(t *testing.T) {
	for _, state := range []contract.WorkflowType{contract.StateCompleted, contract.StateCanceled} {
		in := fixtureInput(t, "empty")
		in.Issues = []contract.Issue{testIssue("a", state), testIssue("b", state)}
		in.Relations = []contract.Relation{relation("ab", "a", "b", contract.Relations), relation("ba", "b", "a", contract.Relations)}
		got := analyze(t, build(t, in), in.Review)
		if len(got.Cycles) != 1 {
			t.Fatal("terminal cycle disappeared")
		}
	}
}

func TestAnalyzerLargeGraphs(t *testing.T) {
	t.Run("deep chain and SCC", func(t *testing.T) {
		const size = 25000
		in := fixtureInput(t, "empty")
		id := func(n int) contract.ID { return contract.ID(fmt.Sprintf("n%05d", n)) }
		for n := 0; n < size; n++ {
			in.Issues = append(in.Issues, testIssue(id(n), contract.StateUnstarted))
			if n > 0 {
				in.Relations = append(in.Relations, relation(contract.ID(fmt.Sprint("r", n)), id(n-1), id(n), contract.Relations))
			}
		}
		got := analyze(t, build(t, in), in.Review)
		if len(got.Nodes) != size || len(got.Edges) != size-1 || len(got.Cycles) != 0 {
			t.Fatal("deep graph lost nodes or edges, or invented a cycle")
		}
		in.Relations = append(in.Relations, relation("closing", id(size-1), id(0), contract.Relations))
		got = analyze(t, build(t, in), in.Review)
		if len(got.Cycles) != 1 || len(got.Cycles[0].NodeIDs) != size || len(got.Cycles[0].EdgeIDs) != size {
			t.Fatal("deep SCC lost membership")
		}
	})
}
