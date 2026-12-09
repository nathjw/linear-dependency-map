package graph_test

import (
	"fmt"
	"reflect"
	"slices"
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
	assertChain(t, got.LongestChain, contract.ChainDisabled, "cyclic", 0, nil, nil)
	// Incomplete takes precedence without hiding the cycles already observed.
	g.Meta.Completeness.Relations = false
	partial := analyze(t, g, in.Review)
	assertChain(t, partial.LongestChain, contract.ChainDisabled, "incomplete", 0, nil, nil)
	if !reflect.DeepEqual(partial.Cycles, want) {
		t.Fatal("partial graph lost observed cycle evidence")
	}
}

func TestAnalyzerTerminalCyclesAndEmptySelections(t *testing.T) {
	for _, state := range []contract.WorkflowType{contract.StateCompleted, contract.StateCanceled} {
		in := fixtureInput(t, "empty")
		in.Issues = []contract.Issue{testIssue("a", state), testIssue("b", state)}
		assertChain(t, analyze(t, build(t, in), in.Review).LongestChain, contract.ChainEmpty, "", 0, nil, nil)
		in.Relations = []contract.Relation{relation("ab", "a", "b", contract.Relations), relation("ba", "b", "a", contract.Relations)}
		got := analyze(t, build(t, in), in.Review)
		assertChain(t, got.LongestChain, contract.ChainDisabled, "cyclic", 0, nil, nil)
		if len(got.Cycles) != 1 {
			t.Fatal("terminal cycle disappeared")
		}
		// Even with eligible isolated work, a terminal primary cycle disables chains.
		in.Issues = append(in.Issues, testIssue("unfinished", contract.StateUnstarted))
		assertChain(t, analyze(t, build(t, in), in.Review).LongestChain, contract.ChainDisabled, "cyclic", 0, nil, nil)
	}
	in := fixtureInput(t, "empty")
	in.Meta.Completeness.Issues = false
	assertChain(t, analyze(t, build(t, in), in.Review).LongestChain, contract.ChainDisabled, "incomplete", 0, nil, nil)
}

func TestAnalyzerLongestChainDisconnectedTiesAndShortcuts(t *testing.T) {
	in := fixtureInput(t, "empty")
	for _, id := range []contract.ID{"a", "b", "c", "d", "e", "f", "g", "isolated", "short"} {
		in.Issues = append(in.Issues, testIssue(id, contract.StateUnstarted))
	}
	pairs := [][2]contract.ID{{"a", "b"}, {"a", "c"}, {"b", "d"}, {"c", "d"}, {"a", "d"}, {"e", "f"}, {"f", "g"}, {"e", "short"}}
	for i, pair := range pairs {
		in.Relations = append(in.Relations, relation(contract.ID(fmt.Sprint("r", i)), pair[0], pair[1], contract.Relations))
	}
	got := analyze(t, build(t, in), in.Review)
	assertChain(t, got.LongestChain, contract.ChainAvailable, "", 3, []contract.ID{"a", "b", "c", "d", "e", "f", "g"}, []string{"a->b", "a->c", "b->d", "c->d", "e->f", "f->g"})
}

func TestAnalyzerNeverBridgesExcludedNodes(t *testing.T) {
	for _, kind := range []string{"completed", "canceled", "context"} {
		t.Run(kind, func(t *testing.T) {
			in := fixtureInput(t, "empty")
			middle := testIssue("middle", contract.WorkflowType(kind))
			if kind == "context" {
				middle.TeamID, middle.State.Type = "team-b", contract.StateUnstarted
			}
			in.Issues = []contract.Issue{testIssue("a", contract.StateUnstarted), testIssue("b", contract.StateUnstarted), middle}
			in.Relations = []contract.Relation{relation("am", "a", "middle", contract.Relations), relation("mb", "middle", "b", contract.Relations)}
			got := analyze(t, build(t, in), in.Review)
			assertChain(t, got.LongestChain, contract.ChainAvailable, "", 1, []contract.ID{"a", "b"}, nil)
			if len(got.Edges) != 2 {
				t.Fatal("analysis dropped displayed evidence")
			}
		})
	}
}

func TestAnalyzerLargeGraphs(t *testing.T) {
	// 2^2000 tied maximum paths: a path-enumerating implementation cannot
	// finish this fixture. Each node and edge belongs to a maximum chain.
	t.Run("exponential ties", func(t *testing.T) {
		const layers = 2000
		in := fixtureInput(t, "empty")
		id := func(n int) contract.ID { return contract.ID(fmt.Sprintf("n%05d", n)) }
		for n := 0; n < layers*2; n++ {
			in.Issues = append(in.Issues, testIssue(id(n), contract.StateUnstarted))
		}
		for layer := 0; layer < layers-1; layer++ {
			for a := 0; a < 2; a++ {
				for b := 0; b < 2; b++ {
					from, to := id(layer*2+a), id((layer+1)*2+b)
					in.Relations = append(in.Relations, relation(contract.ID(fmt.Sprintf("r%d-%d-%d", layer, a, b)), from, to, contract.Relations))
				}
			}
		}
		got := analyze(t, build(t, in), in.Review)
		if got.LongestChain.Status != contract.ChainAvailable || got.LongestChain.Length != layers || len(got.LongestChain.NodeIDs) != 2*layers || len(got.LongestChain.EdgeIDs) != 4*(layers-1) || len(got.Cycles) != 0 {
			t.Fatalf("large tied graph: chain length=%d nodes=%d edges=%d", got.LongestChain.Length, len(got.LongestChain.NodeIDs), len(got.LongestChain.EdgeIDs))
		}
	})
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
		if got.LongestChain.Length != size || len(got.LongestChain.NodeIDs) != size || len(got.LongestChain.EdgeIDs) != size-1 {
			t.Fatal("deep chain lost membership")
		}
		in.Relations = append(in.Relations, relation("closing", id(size-1), id(0), contract.Relations))
		got = analyze(t, build(t, in), in.Review)
		assertChain(t, got.LongestChain, contract.ChainDisabled, "cyclic", 0, nil, nil)
		if len(got.Cycles) != 1 || len(got.Cycles[0].NodeIDs) != size || len(got.Cycles[0].EdgeIDs) != size {
			t.Fatal("deep SCC lost membership")
		}
	})
}

func assertChain(t *testing.T, got contract.LongestChain, status contract.ChainStatus, reason string, length int, nodes []contract.ID, edges []string) {
	t.Helper()
	if got.Status != status || got.Reason != reason || got.Length != length || !slices.Equal(got.NodeIDs, nodes) || !slices.Equal(got.EdgeIDs, edges) || got.NodeIDs == nil || got.EdgeIDs == nil {
		t.Fatalf("chain = %+v; want %s/%s length=%d nodes=%v edges=%v", got, status, reason, length, nodes, edges)
	}
}
