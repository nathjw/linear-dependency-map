package graph_test

import (
	"context"
	"errors"
	"math/rand"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
	"github.com/nathjw/linear-dependency-map/internal/fixtures"
	"github.com/nathjw/linear-dependency-map/internal/graph"
)

func TestAnalyzerFixtureOracles(t *testing.T) {
	for _, name := range fixtures.Names() {
		f, err := fixtures.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range f.Cases {
			t.Run(name+"/"+c.Name, func(t *testing.T) {
				got := analyze(t, build(t, c.Input), c.Input.Review)
				if !reflect.DeepEqual(got, c.Expected) {
					t.Fatalf("analysis differs from F0 oracle\ngot: %s\nwant: %s", asJSON(t, got), asJSON(t, c.Expected))
				}
			})
		}
	}
}

func TestAnalyzerReadinessEvidence(t *testing.T) {
	for _, tt := range []struct {
		name      string
		states    []contract.WorkflowType
		missing   bool
		partial   bool
		status    contract.ReadinessStatus
		blockers  []contract.ID
		attention []contract.ID
		reasons   []string
	}{
		{name: "isolated", status: contract.ReadinessClear},
		{name: "completed", states: []contract.WorkflowType{contract.StateCompleted}, status: contract.ReadinessClear},
		{name: "known unfinished", states: []contract.WorkflowType{contract.StateTriage, contract.StateBacklog, contract.StateUnstarted, contract.StateStarted}, status: contract.ReadinessBlocked, blockers: []contract.ID{"a", "b", "c", "d"}},
		{name: "cancelled", states: []contract.WorkflowType{contract.StateCanceled}, status: contract.ReadinessAttention, attention: []contract.ID{"a"}, reasons: []string{"canceled_blocker"}},
		{name: "unknown", states: []contract.WorkflowType{"future", ""}, status: contract.ReadinessAttention, attention: []contract.ID{"a", "b"}, reasons: []string{"unknown_blocker"}},
		{name: "unavailable", missing: true, status: contract.ReadinessAttention, attention: []contract.ID{"missing"}, reasons: []string{"incomplete_data", "unavailable_blocker"}},
		{name: "partial clear", partial: true, states: []contract.WorkflowType{contract.StateCompleted}, status: contract.ReadinessUnknown, reasons: []string{"incomplete_data"}},
		{name: "partial blocked", partial: true, states: []contract.WorkflowType{contract.StateStarted}, status: contract.ReadinessBlocked, blockers: []contract.ID{"a"}, reasons: []string{"incomplete_data"}},
		{name: "mixed evidence", partial: true, missing: true, states: []contract.WorkflowType{contract.StateStarted, contract.StateCanceled, "future", contract.StateCompleted}, status: contract.ReadinessAttention, blockers: []contract.ID{"a"}, attention: []contract.ID{"b", "c", "missing"}, reasons: []string{"canceled_blocker", "incomplete_data", "unavailable_blocker", "unknown_blocker"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixtureInput(t, "empty")
			in.Issues = []contract.Issue{testIssue("target", contract.StateUnstarted)}
			for i, state := range tt.states {
				id := contract.ID(string(rune('a' + i)))
				in.Issues = append(in.Issues, testIssue(id, state))
				in.Relations = append(in.Relations, relation(id, id, "target", contract.InverseRelations))
			}
			if tt.missing {
				in.Relations = append(in.Relations, relation("missing", "missing", "target", contract.InverseRelations))
			}
			if tt.partial {
				in.Meta.Completeness.Relations = false
			}
			got := nodeByID(t, analyze(t, build(t, in), in.Review), "target").Readiness
			if got.Status != tt.status || !slices.Equal(got.BlockerIDs, tt.blockers) || !slices.Equal(got.AttentionIDs, tt.attention) || !slices.Equal(got.Reasons, tt.reasons) {
				t.Fatalf("readiness = %+v, want %+v", got, tt)
			}
		})
	}
}

func TestAnalyzerOwnStateAndBlockerBadges(t *testing.T) {
	for _, state := range []contract.WorkflowType{contract.StateTriage, contract.StateBacklog, contract.StateUnstarted, contract.StateStarted, contract.StateCompleted, contract.StateCanceled, "future"} {
		for _, reviewName := range []string{"Actual workflow name", "In Review"} {
			t.Run(string(state)+"/"+reviewName, func(t *testing.T) {
				in := fixtureInput(t, "empty")
				target := testIssue("target", state)
				target.State.Name = reviewName
				in.Issues = []contract.Issue{target, testIssue("blocker", contract.StateStarted), testIssue("attention", contract.StateCanceled)}
				in.Relations = []contract.Relation{relation("blocker", "blocker", "target", contract.Relations), relation("attention", "attention", "target", contract.Relations)}
				in.Meta.Completeness.Relations = false
				n := nodeByID(t, analyze(t, build(t, in), in.Review), "target")
				wantDisplay := contract.DisplayAttention
				if state == contract.StateCompleted || state == contract.StateCanceled {
					if n.Readiness.Status != contract.ReadinessNotApplicable || len(n.Readiness.BlockerIDs)+len(n.Readiness.AttentionIDs)+len(n.Readiness.Reasons) != 0 {
						t.Fatalf("terminal readiness = %+v", n.Readiness)
					}
					wantDisplay = contract.DisplayDone
					if state == contract.StateCanceled {
						wantDisplay = contract.DisplayCanceled
					}
				} else {
					if n.Readiness.Status != contract.ReadinessAttention || !slices.Equal(n.Readiness.BlockerIDs, []contract.ID{"blocker"}) || !slices.Equal(n.Readiness.AttentionIDs, []contract.ID{"attention"}) || !slices.Contains(n.Readiness.Reasons, "incomplete_data") {
						t.Fatalf("lost blocker badge/evidence: %+v", n.Readiness)
					}
					if state == "future" {
						wantDisplay = contract.DisplayUnknown
						if !slices.Contains(n.Readiness.Reasons, "unknown_state") {
							t.Fatal("lost unknown own state")
						}
					}
					if state == contract.StateStarted {
						wantDisplay = contract.DisplayProgress
						if reviewName == "In Review" {
							wantDisplay = contract.DisplayReview
						}
					}
				}
				if n.DisplayStatus != wantDisplay || !reflect.DeepEqual(*n.Issue, target) {
					t.Fatalf("presentation changed workflow or hid state: %+v", n)
				}
			})
		}
	}
}

func TestAnalyzerReviewMapping(t *testing.T) {
	for _, tt := range []struct {
		name, label string
		config      map[contract.ID][]contract.ID
		review      bool
	}{
		{name: "default exact", label: "In Review", review: true},
		{name: "case sensitive", label: "in review"},
		{name: "no trimming", label: "In Review "},
		{name: "configured ID", label: "Peer verification", config: map[contract.ID][]contract.ID{"team-a": {"state-started"}}, review: true},
		{name: "configured disables fallback", label: "In Review", config: map[contract.ID][]contract.ID{"team-a": {"different"}}},
		{name: "empty disables fallback", label: "In Review", config: map[contract.ID][]contract.ID{"team-a": {}}},
		{name: "other team IDs do not apply", label: "Peer verification", config: map[contract.ID][]contract.ID{"team-b": {"state-started"}}},
		{name: "other team does not disable fallback", label: "In Review", config: map[contract.ID][]contract.ID{"team-b": {}}, review: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixtureInput(t, "empty")
			issue := testIssue("a", contract.StateStarted)
			issue.State.Name = tt.label
			in.Issues = []contract.Issue{issue}
			g := build(t, in)
			got := analyze(t, g, contract.ReviewConfig{StateIDsByTeam: tt.config})
			want := contract.DisplayProgress
			if tt.review {
				want = contract.DisplayReview
			}
			if got.Nodes[0].DisplayStatus != want || got.Nodes[0].Readiness.Status != contract.ReadinessClear || !reflect.DeepEqual(*got.Nodes[0].Issue, issue) {
				t.Fatalf("incorrect mapping: %+v", got.Nodes[0])
			}
			baseline := analyze(t, g, contract.ReviewConfig{})
			got.Nodes[0].DisplayStatus = baseline.Nodes[0].DisplayStatus
			if !reflect.DeepEqual(got, baseline) {
				t.Fatal("review mapping changed analysis beyond presentation")
			}
		})
	}
	// Configured IDs never override the actual type, including unknown types.
	for _, state := range []contract.WorkflowType{contract.StateCompleted, contract.StateCanceled, contract.StateUnstarted, "future"} {
		in := fixtureInput(t, "empty")
		in.Issues = []contract.Issue{testIssue("a", state)}
		g := build(t, in)
		config := contract.ReviewConfig{StateIDsByTeam: map[contract.ID][]contract.ID{"team-a": {in.Issues[0].State.ID}}}
		if !reflect.DeepEqual(analyze(t, g, config), analyze(t, g, contract.ReviewConfig{})) {
			t.Fatalf("mapping overrides raw type %q", state)
		}
	}
}

func TestAnalyzerIncompleteAndUnknownNeverStartable(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		in := fixtureInput(t, "empty")
		in.Issues = []contract.Issue{testIssue("a", contract.StateUnstarted), testIssue("b", "future")}
		in.Meta.Completeness = contract.Completeness{Issues: mask&1 != 0, Relations: mask&2 != 0, Endpoints: mask&4 != 0}
		got := analyze(t, build(t, in), in.Review)
		if got.Nodes[1].Readiness.Status != contract.ReadinessUnknown || got.Nodes[1].DisplayStatus != contract.DisplayUnknown {
			t.Fatal("unknown state presented as startable", got.Nodes[1])
		}
		if mask == 7 {
			if got.Nodes[0].DisplayStatus != contract.DisplayStartable || got.LongestChain.Length != 1 || !slices.Equal(got.LongestChain.NodeIDs, []contract.ID{"a", "b"}) {
				t.Fatal("complete isolated work lost", got)
			}
		} else if got.Nodes[0].DisplayStatus != contract.DisplayUnknown || got.Nodes[0].Readiness.Status != contract.ReadinessUnknown || got.LongestChain.Status != contract.ChainDisabled || got.LongestChain.Reason != "incomplete" {
			t.Fatalf("partial mask %d looks complete: %+v", mask, got)
		}
	}
}

func TestAnalyzerContextReadiness(t *testing.T) {
	for _, state := range []contract.WorkflowType{contract.StateUnstarted, contract.StateStarted, contract.StateCompleted, contract.StateCanceled, "future"} {
		in := fixtureInput(t, "empty")
		outside := testIssue("outside", state)
		outside.TeamID = "team-b"
		outside.State.Name = "In Review"
		in.Issues = []contract.Issue{testIssue("a", contract.StateUnstarted), outside}
		in.Relations = []contract.Relation{relation("in", "outside", "a", contract.Relations), relation("out", "a", "outside", contract.Relations)}
		got := analyze(t, build(t, in), in.Review)
		n := nodeByID(t, got, "outside")
		if n.Readiness.Status != contract.ReadinessNotApplicable || len(n.Readiness.BlockerIDs)+len(n.Readiness.AttentionIDs)+len(n.Readiness.Reasons) != 0 || n.DisplayStatus == contract.DisplayStartable {
			t.Fatalf("context dependencies treated as expanded: %+v", n)
		}
		wantDisplay := map[contract.WorkflowType]contract.DisplayStatus{contract.StateStarted: contract.DisplayReview, contract.StateCompleted: contract.DisplayDone, contract.StateCanceled: contract.DisplayCanceled}[state]
		if wantDisplay == "" {
			wantDisplay = contract.DisplayUnknown
		}
		if n.DisplayStatus != wantDisplay || len(got.Cycles) != 0 || got.LongestChain.Length != 1 || !slices.Equal(got.LongestChain.NodeIDs, []contract.ID{"a"}) || len(got.LongestChain.EdgeIDs) != 0 {
			t.Fatalf("context affected selected topology or lost display state: %+v", got)
		}
	}
}

func TestAnalyzerDeterministicAndOwnsOutput(t *testing.T) {
	rng := rand.New(rand.NewSource(2026))
	for _, name := range fixtures.Names() {
		f, err := fixtures.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range f.Cases {
			want := asJSON(t, analyze(t, build(t, c.Input), c.Input.Review))
			for range 4 {
				shuffle(rng, &c.Input)
				g := build(t, c.Input)
				rng.Shuffle(len(g.Nodes), func(i, j int) { g.Nodes[i], g.Nodes[j] = g.Nodes[j], g.Nodes[i] })
				rng.Shuffle(len(g.Edges), func(i, j int) { g.Edges[i], g.Edges[j] = g.Edges[j], g.Edges[i] })
				for i := range g.Edges {
					slices.Reverse(g.Edges[i].RelationIDs)
				}
				before := asJSON(t, g)
				got := analyze(t, g, c.Input.Review)
				if asJSON(t, got) != want || asJSON(t, g) != before {
					t.Fatalf("%s/%s mutated input or depends on ordering", name, c.Name)
				}
				for i := range got.Nodes {
					n := &got.Nodes[i]
					n.Readiness.BlockerIDs = append(n.Readiness.BlockerIDs, "changed")
					n.ContextReasons = append(n.ContextReasons, "changed")
					if n.Issue != nil {
						n.Issue.Title = "changed"
						if n.Issue.ProjectID != nil {
							*n.Issue.ProjectID = "changed"
						}
						if n.Issue.MilestoneID != nil {
							*n.Issue.MilestoneID = "changed"
						}
						if n.Issue.Assignee != nil {
							n.Issue.Assignee.Name = "changed"
						}
					}
					if n.UnavailableReason != nil {
						*n.UnavailableReason = contract.Missing
					}
				}
				for i := range got.Edges {
					got.Edges[i].RelationIDs[0] = "changed"
				}
				for i := range got.Meta.Warnings {
					got.Meta.Warnings[i].IssueIDs = append(got.Meta.Warnings[i].IssueIDs, "changed")
				}
				if got.Meta.LastSuccessfulAt != nil {
					*got.Meta.LastSuccessfulAt = time.Time{}
				}
				if len(got.Selection.Milestones.IDs) > 0 {
					got.Selection.Milestones.IDs[0] = "changed"
				}
				if asJSON(t, g) != before {
					t.Fatalf("%s/%s shares mutable output with input", name, c.Name)
				}
			}
		}
	}
}

func TestAnalyzerCancellationAndConcurrentReuse(t *testing.T) {
	in := fixtureInput(t, "large")
	g := build(t, in)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	deadline, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	for _, tt := range []struct {
		ctx context.Context
		err error
	}{{ctx, context.Canceled}, {deadline, context.DeadlineExceeded}} {
		got, err := (graph.Analyzer{}).Analyze(tt.ctx, g, in.Review)
		if !errors.Is(err, tt.err) || !reflect.DeepEqual(got, contract.MapSnapshot{}) {
			t.Fatalf("canceled analysis returned a usable result: %+v, %v", got, err)
		}
	}
	// Interrupt preparation, readiness, each SCC traversal and each DP pass.
	for _, after := range []int{100, 2700, 4000, 6500, 8800, 9300} {
		ctx, cancel := context.WithCancel(context.Background())
		during := &cancelDuringAnalysis{Context: ctx, cancel: cancel, after: after}
		got, err := (graph.Analyzer{}).Analyze(during, g, in.Review)
		cancel()
		if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, contract.MapSnapshot{}) {
			t.Fatalf("in-flight cancellation at %d ignored: %v", after, err)
		}
	}
	want := analyze(t, g, in.Review)
	analyzer := graph.Analyzer{}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := analyzer.Analyze(context.Background(), g, in.Review)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("concurrent analysis changed: %v", err)
			}
			got.Nodes[0].Issue.Title = "independent output"
		})
	}
	wg.Wait()
}

type cancelDuringAnalysis struct {
	context.Context
	cancel       context.CancelFunc
	calls, after int
}

func (c *cancelDuringAnalysis) Err() error {
	c.calls++
	if c.calls == c.after {
		c.cancel()
	}
	return c.Context.Err()
}

func TestAnalyzerRejectsBrokenGraph(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*contract.Graph)
	}{
		{"version", func(g *contract.Graph) { g.Meta.ContractVersion = "future" }},
		{"selection", func(g *contract.Graph) { g.Selection.TeamID = "" }},
		{"node ID", func(g *contract.Graph) { g.Nodes[0].ID = "" }},
		{"duplicate node", func(g *contract.Graph) { g.Nodes = append(g.Nodes, g.Nodes[0]) }},
		{"missing issue", func(g *contract.Graph) { g.Nodes[0].Issue = nil }},
		{"wrong issue", func(g *contract.Graph) { g.Nodes[0].Issue.ID = "other" }},
		{"scope", func(g *contract.Graph) { g.Nodes[0].Scope = "future" }},
		{"unavailable issue", func(g *contract.Graph) { g.Nodes[0].Scope = contract.ScopeUnavailable }},
		{"dangling edge", func(g *contract.Graph) { g.Edges[0].Source = "absent" }},
		{"edge ID", func(g *contract.Graph) { g.Edges[0].ID = "backwards" }},
		{"duplicate edge", func(g *contract.Graph) { g.Edges = append(g.Edges, g.Edges[0]) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixtureInput(t, "duplicate-inverse")
			g := build(t, in)
			tt.change(&g)
			got, err := (graph.Analyzer{}).Analyze(context.Background(), g, in.Review)
			if err == nil || !reflect.DeepEqual(got, contract.MapSnapshot{}) {
				t.Fatalf("invalid graph yielded a result: %+v, %v", got, err)
			}
		})
	}
	in := fixtureInput(t, "external-unreadable")
	g := build(t, in)
	g.Meta.Completeness = contract.Completeness{Issues: true, Relations: true, Endpoints: true}
	got := analyze(t, g, in.Review)
	if got.Meta.Completeness.Endpoints || got.LongestChain.Reason != "incomplete" {
		t.Fatal("placeholder treated as complete", got)
	}
}

func analyze(t *testing.T, g contract.Graph, review contract.ReviewConfig) contract.MapSnapshot {
	t.Helper()
	got, err := (graph.Analyzer{}).Analyze(context.Background(), g, review)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func nodeByID(t *testing.T, snapshot contract.MapSnapshot, id contract.ID) contract.Node {
	t.Helper()
	for _, n := range snapshot.Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("missing node %s", id)
	return contract.Node{}
}

func testIssue(id contract.ID, state contract.WorkflowType) contract.Issue {
	project := contract.ID("project-a")
	return contract.Issue{ID: id, Identifier: "TEST-" + string(id), TeamID: "team-a", ProjectID: &project, State: contract.WorkflowState{ID: contract.ID("state-" + string(state)), Name: "Actual workflow name", Type: state}}
}
