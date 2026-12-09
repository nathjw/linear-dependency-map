package graph_test

import (
	"context"
	"encoding/json"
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

func TestBuilderFoundationFixtures(t *testing.T) {
	for _, name := range fixtures.Names() {
		f, err := fixtures.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range f.Cases {
			t.Run(name+"/"+c.Name, func(t *testing.T) {
				got := build(t, c.Input)
				want := c.Expected.Graph
				// F0 records analyzed snapshots. Only B2's readiness/display
				// fields are reset to their documented builder boundary values.
				for i := range want.Nodes {
					n := &want.Nodes[i]
					status := contract.ReadinessNotApplicable
					if n.Scope == contract.ScopePrimary {
						status = contract.ReadinessUnknown
					}
					n.Readiness = contract.Readiness{Status: status, BlockerIDs: []contract.ID{}, AttentionIDs: []contract.ID{}, Reasons: []string{}}
					n.DisplayStatus = contract.DisplayUnknown
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("graph differs from F0 oracle\ngot: %s\nwant: %s", asJSON(t, got), asJSON(t, want))
				}
				if gotCounts := counts(got); gotCounts != c.Expected.Counts {
					t.Fatalf("primary/context totals = %+v, want %+v", gotCounts, c.Expected.Counts)
				}
			})
		}
	}
}

func TestBuilderBlockingEvidence(t *testing.T) {
	in := fixtureInput(t, "duplicate-inverse")
	// Duplicate issue hydration and relation observations must not duplicate
	// nodes or discard the distinct IDs backing an edge.
	in.Issues = append(in.Issues, in.Issues[0])
	in.Relations = []contract.Relation{
		relation("r1", "a", "b", contract.Relations),
		relation("r1", "a", "b", contract.InverseRelations),
		relation("r2", "a", "b", contract.InverseRelations),
		relation("r3", "b", "a", contract.InverseRelations),
		relation("r4", "b", "b", contract.Relations),
	}
	for _, kind := range []contract.RelationType{"related", "duplicate", "similar", "parent", "subIssue", "blocked_by", "future-type"} {
		in.Relations = append(in.Relations, contract.Relation{ID: contract.ID(kind), Type: kind, IssueID: "c", RelatedIssueID: "hidden", ObservedVia: contract.InverseRelations})
	}
	got := build(t, in)
	want := []contract.Edge{
		{ID: "a->b", Source: "a", Target: "b", RelationIDs: []contract.ID{"r1", "r2"}},
		{ID: "b->a", Source: "b", Target: "a", RelationIDs: []contract.ID{"r3"}},
		{ID: "b->b", Source: "b", Target: "b", RelationIDs: []contract.ID{"r4"}},
	}
	if !reflect.DeepEqual(got.Edges, want) || len(got.Nodes) != 3 || !got.Meta.Completeness.Complete() {
		t.Fatalf("blocking evidence lost or invented: %s", asJSON(t, got))
	}
	// All raw issue fields, including identifiers, workflow metadata and URLs,
	// survive unchanged. Node identity follows ID even if identifiers collide.
	in.Issues[1].Identifier = in.Issues[0].Identifier
	got = build(t, in)
	for i, node := range got.Nodes {
		if !reflect.DeepEqual(*node.Issue, in.Issues[i]) || node.ID != in.Issues[i].ID {
			t.Fatalf("issue metadata changed: %+v", node)
		}
	}
}

func TestBuilderContextBoundary(t *testing.T) {
	in := fixtureInput(t, "external-unreadable")
	// This accessible endpoint has no project or milestone; its membership
	// cannot be inferred from the selected project's associated teams.
	noProject := in.Issues[0]
	noProject.ID, noProject.ProjectID, noProject.MilestoneID = "no-project", nil, nil
	in.Issues = append(in.Issues, noProject)
	in.Relations = append(in.Relations,
		relation("r-none", "a", "no-project", contract.Relations),
		relation("r-context-only", "incoming", "outgoing", contract.Relations),
		relation("r-context-hidden", "incoming", "hidden-second-hop", contract.InverseRelations),
	)
	got := build(t, in)
	if !reflect.DeepEqual(counts(got), contract.Counts{Primary: 1, Context: 3, Unavailable: 1}) {
		t.Fatalf("context leaked into totals: %+v", counts(got))
	}
	if len(got.Edges) != 4 {
		t.Fatalf("expanded beyond direct neighbours: %+v", got.Edges)
	}
	wantReasons := map[contract.ID][]string{
		"a": {}, "incoming": {"archived", "project", "team"},
		"outgoing": {"milestone"}, "no-project": {"milestone", "project"}, "unreadable": {},
	}
	for _, node := range got.Nodes {
		want, ok := wantReasons[node.ID]
		if !ok || !reflect.DeepEqual(node.ContextReasons, want) {
			t.Fatalf("unexpected context: %+v", node)
		}
	}
}

func TestBuilderMissingEndpoints(t *testing.T) {
	for _, reason := range []contract.UnavailableReason{"", contract.Missing, contract.Unreadable} {
		t.Run("reason-"+string(reason), func(t *testing.T) {
			in := fixtureInput(t, "isolated")
			in.Relations = []contract.Relation{
				relation("r-in", "hidden-in", "a", contract.InverseRelations),
				relation("r-out", "a", "unavailable-r-out-target", contract.Relations),
			}
			if reason != "" {
				in.Unavailable = []contract.UnavailableEndpoint{{ID: "hidden-in", Reason: reason}}
			}
			got := build(t, in)
			if got.Meta.Completeness != (contract.Completeness{Issues: true, Relations: true, Endpoints: false}) || len(got.Meta.Warnings) != 2 {
				t.Fatalf("missing endpoint looks complete: %+v", got.Meta)
			}
			if counts(got) != (contract.Counts{Primary: 3, Unavailable: 2}) || len(got.Edges) != 2 {
				t.Fatalf("lost a known dependency or invented primary membership: %s", asJSON(t, got))
			}
			for _, node := range got.Nodes {
				if node.Scope != contract.ScopeUnavailable {
					continue
				}
				want := contract.Missing
				if node.ID == "hidden-in" && reason != "" {
					want = reason
				}
				if node.Issue != nil || node.UnavailableReason == nil || *node.UnavailableReason != want || len(node.ContextReasons) != 0 || node.Readiness.Status != contract.ReadinessNotApplicable {
					t.Fatalf("placeholder invented data: %+v", node)
				}
			}
		})
	}
}

func TestBuilderNeverUpgradesCompleteness(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		in := fixtureInput(t, "duplicate-inverse")
		in.Meta.Completeness = contract.Completeness{Issues: mask&1 != 0, Relations: mask&2 != 0, Endpoints: mask&4 != 0}
		got := build(t, in)
		if got.Meta.Completeness != in.Meta.Completeness {
			t.Fatalf("completeness changed after deduplication: %+v -> %+v", in.Meta.Completeness, got.Meta.Completeness)
		}
	}
	in := fixtureInput(t, "partial")
	in.Issues, in.Relations = nil, nil
	got := build(t, in)
	if got.Meta.Completeness.Complete() || !reflect.DeepEqual(got.Meta, in.Meta) || len(got.Nodes) != 0 {
		t.Fatal("empty partial result became a complete empty graph")
	}
}

func TestBuilderConflictingRelations(t *testing.T) {
	for _, tt := range []struct {
		name   string
		second contract.Relation
		edges  []string
	}{
		{"opposite direction", relation("r1", "b", "a", contract.InverseRelations), []string{"a->b", "b->a"}},
		{"different endpoint", relation("r1", "a", "c", contract.InverseRelations), []string{"a->b", "a->c"}},
		{"different type", contract.Relation{ID: "r1", Type: "related", IssueID: "a", RelatedIssueID: "b", ObservedVia: contract.InverseRelations}, []string{"a->b"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixtureInput(t, "isolated")
			in.Relations = []contract.Relation{relation("r1", "a", "b", contract.Relations), tt.second}
			got := build(t, in)
			if got.Meta.Completeness != (contract.Completeness{Issues: true, Endpoints: true}) {
				t.Fatalf("conflicting relation presented as certain: %+v", got.Meta)
			}
			ids := []string{}
			for _, edge := range got.Edges {
				ids = append(ids, edge.ID)
				if !slices.Equal(edge.RelationIDs, []contract.ID{"r1"}) {
					t.Fatal("lost relation provenance", edge)
				}
			}
			if !slices.Equal(ids, tt.edges) || len(got.Meta.Warnings) != 1 || got.Meta.Warnings[0].Code != "conflicting_relation" {
				t.Fatalf("lost conflicting evidence: %s", asJSON(t, got))
			}
			slices.Reverse(in.Relations)
			if again := build(t, in); !reflect.DeepEqual(got, again) {
				t.Fatal("conflict handling depends on input order")
			}
		})
	}
}

func TestBuilderDoesNotExpandUnrelatedEvidence(t *testing.T) {
	in := fixtureInput(t, "isolated")
	in.Relations = []contract.Relation{
		relation("r-outside", "outside", "missing", contract.Relations),
		relation("r-outside", "missing", "outside", contract.InverseRelations),
	}
	in.Unavailable = []contract.UnavailableEndpoint{{ID: "missing", Reason: contract.Unreadable}}
	got := build(t, in)
	if !got.Meta.Completeness.Complete() || len(got.Meta.Warnings) != 0 || len(got.Edges) != 0 || counts(got) != (contract.Counts{Primary: 3}) {
		t.Fatalf("unrelated data expanded scope: %s", asJSON(t, got))
	}
}

func TestBuilderShuffledInput(t *testing.T) {
	rng := rand.New(rand.NewSource(101))
	for _, name := range fixtures.Names() {
		f, err := fixtures.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range f.Cases {
			t.Run(name+"/"+c.Name, func(t *testing.T) {
				want := asJSON(t, build(t, c.Input))
				for range 5 {
					shuffle(rng, &c.Input)
					if got := asJSON(t, build(t, c.Input)); got != want {
						t.Fatal("shuffled input changed graph ordering, identity or metadata")
					}
				}
			})
		}
	}
	// Exercise unordered/doubled warnings, conflicting relations, repeated
	// unreadability evidence and duplicate selection IDs beyond F0's fixtures.
	in := fixtureInput(t, "external-unreadable")
	in.Selection.Milestones.IDs = []contract.ID{"m1", "m1"}
	in.Unavailable = append(in.Unavailable, contract.UnavailableEndpoint{ID: "unreadable", Reason: contract.Missing})
	in.Meta.Warnings = append(in.Meta.Warnings,
		contract.Warning{Code: "relations_incomplete", Message: "Partial relation connection.", IssueIDs: []contract.ID{"outgoing", "a", "a"}},
		in.Meta.Warnings[0],
	)
	in.Relations = append(in.Relations, relation("r-incoming-a", "a", "incoming", contract.Relations))
	want := asJSON(t, build(t, in))
	for range 20 {
		shuffle(rng, &in)
		if got := asJSON(t, build(t, in)); got != want {
			t.Fatal("uncertainty/provenance depends on source ordering")
		}
	}
}

func TestBuilderOwnsOutput(t *testing.T) {
	in := fixtureInput(t, "duplicate-inverse")
	in.Selection.Milestones = contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m2", "m1", "m1"}, IncludeNoMilestone: true}
	in.Issues[0].Assignee = &contract.Person{ID: "person", Name: "Original"}
	in.Meta.Warnings = []contract.Warning{{Code: "example", Message: "Preserve this warning.", IssueIDs: []contract.ID{"b", "a"}}}
	before := asJSON(t, in)
	got := build(t, in)
	want := asJSON(t, got)
	if asJSON(t, in) != before {
		t.Fatal("Build mutated its input")
	}
	got.Selection.Milestones.IDs[0] = "changed"
	*got.Meta.LastSuccessfulAt = time.Time{}
	got.Meta.Warnings[0].IssueIDs[0] = "changed"
	got.Edges[0].RelationIDs[0] = "changed"
	for _, node := range got.Nodes {
		node.Issue.Title = "changed"
		node.Issue.State.Name = "changed"
		*node.Issue.ProjectID = "changed"
		*node.Issue.MilestoneID = "changed"
		if node.Issue.Assignee != nil {
			node.Issue.Assignee.Name = "changed"
		}
	}
	if asJSON(t, in) != before || asJSON(t, build(t, in)) != want {
		t.Fatal("graph shares mutable data with loader/cache or a later build")
	}
}

func TestBuilderInvalidInputs(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*contract.GraphInput)
	}{
		{"version", func(in *contract.GraphInput) { in.Meta.ContractVersion = "ldm.future" }},
		{"empty explicit", func(in *contract.GraphInput) {
			in.Selection.Milestones = contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{}}
		}},
		{"invalid all", func(in *contract.GraphInput) { in.Selection.Milestones.IncludeNoMilestone = false }},
		{"bad issue ID", func(in *contract.GraphInput) { in.Issues[0].ID = "a->b" }},
		{"contradictory issue", func(in *contract.GraphInput) {
			other := in.Issues[0]
			other.Title = "Different snapshot"
			in.Issues = append(in.Issues, other)
		}},
		{"missing relation ID", func(in *contract.GraphInput) {
			in.Relations = []contract.Relation{relation("", "a", "b", contract.Relations)}
		}},
		{"missing endpoint identity", func(in *contract.GraphInput) {
			in.Relations = []contract.Relation{relation("r", "a", "", contract.Relations)}
		}},
		{"bad unavailable ID", func(in *contract.GraphInput) {
			in.Unavailable = []contract.UnavailableEndpoint{{ID: "", Reason: contract.Missing}}
		}},
		{"bad unavailable reason", func(in *contract.GraphInput) {
			in.Unavailable = []contract.UnavailableEndpoint{{ID: "missing", Reason: "future"}}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			in := fixtureInput(t, "isolated")
			tt.change(&in)
			got, err := (graph.Builder{}).Build(context.Background(), in)
			if err == nil || !reflect.DeepEqual(got, contract.Graph{}) {
				t.Fatalf("invalid input yielded a usable graph: %+v, %v", got, err)
			}
		})
	}
}

func TestBuilderCancellation(t *testing.T) {
	in := fixtureInput(t, "large")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	deadline, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	for _, tt := range []struct {
		ctx context.Context
		err error
	}{{ctx, context.Canceled}, {deadline, context.DeadlineExceeded}} {
		got, err := (graph.Builder{}).Build(tt.ctx, in)
		if !errors.Is(err, tt.err) || !reflect.DeepEqual(got, contract.Graph{}) {
			t.Fatalf("cancellation returned a partial graph: %+v, %v", got, err)
		}
	}
	// Trigger a real cancellation during construction without sleeps or a race
	// against a small graph completing before another goroutine can run.
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	during := &cancelDuringBuild{Context: ctx, cancel: cancel}
	got, err := (graph.Builder{}).Build(during, in)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, contract.Graph{}) {
		t.Fatalf("in-flight cancellation ignored: %+v, %v", got, err)
	}
}

func TestBuilderConcurrentReuse(t *testing.T) {
	in := fixtureInput(t, "reference")
	builder := graph.Builder{}
	want := build(t, in)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			got, err := builder.Build(context.Background(), in)
			if err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("concurrent build changed output: %v", err)
				return
			}
			got.Nodes[0].Issue.Title = "independent output"
		})
	}
	wg.Wait()
}

type cancelDuringBuild struct {
	context.Context
	cancel context.CancelFunc
	calls  int
}

func (c *cancelDuringBuild) Err() error {
	c.calls++
	if c.calls == 10 {
		c.cancel()
	}
	return c.Context.Err()
}

func build(t *testing.T, in contract.GraphInput) contract.Graph {
	t.Helper()
	got, err := (graph.Builder{}).Build(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func fixtureInput(t *testing.T, name string) contract.GraphInput {
	t.Helper()
	f, err := fixtures.Read(name)
	if err != nil {
		t.Fatal(err)
	}
	return f.Cases[0].Input
}

func relation(id, source, target contract.ID, via contract.RelationView) contract.Relation {
	return contract.Relation{ID: id, Type: contract.RelationBlocks, IssueID: source, RelatedIssueID: target, ObservedVia: via}
}

func counts(g contract.Graph) contract.Counts {
	c := contract.Counts{}
	for _, node := range g.Nodes {
		switch node.Scope {
		case contract.ScopePrimary:
			c.Primary++
		case contract.ScopeContext:
			c.Context++
		case contract.ScopeUnavailable:
			c.Unavailable++
		}
	}
	return c
}

func asJSON(t *testing.T, value any) string {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func shuffle(rng *rand.Rand, in *contract.GraphInput) {
	rng.Shuffle(len(in.Issues), func(i, j int) { in.Issues[i], in.Issues[j] = in.Issues[j], in.Issues[i] })
	rng.Shuffle(len(in.Relations), func(i, j int) { in.Relations[i], in.Relations[j] = in.Relations[j], in.Relations[i] })
	rng.Shuffle(len(in.Unavailable), func(i, j int) { in.Unavailable[i], in.Unavailable[j] = in.Unavailable[j], in.Unavailable[i] })
	rng.Shuffle(len(in.Selection.Milestones.IDs), func(i, j int) {
		in.Selection.Milestones.IDs[i], in.Selection.Milestones.IDs[j] = in.Selection.Milestones.IDs[j], in.Selection.Milestones.IDs[i]
	})
	rng.Shuffle(len(in.Meta.Warnings), func(i, j int) { in.Meta.Warnings[i], in.Meta.Warnings[j] = in.Meta.Warnings[j], in.Meta.Warnings[i] })
	for _, warning := range in.Meta.Warnings {
		rng.Shuffle(len(warning.IssueIDs), func(i, j int) { warning.IssueIDs[i], warning.IssueIDs[j] = warning.IssueIDs[j], warning.IssueIDs[i] })
	}
}
