package fixtures

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

func TestFixtureContracts(t *testing.T) {
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			f, err := Read(name)
			if err != nil {
				t.Fatal(err)
			}
			b, err := json.Marshal(f)
			if err != nil {
				t.Fatal(err)
			}
			roundtrip, err := Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f, roundtrip) {
				t.Fatal("fixture changed on typed round trip")
			}
			assertCollections(t, reflect.ValueOf(f))
			seenSelections := map[string]bool{}
			for _, c := range f.Cases {
				s, err := contract.CanonicalSelection(c.Input.Selection)
				if err != nil {
					t.Fatal(err)
				}
				key, _ := json.Marshal(s)
				if seenSelections[string(key)] {
					t.Fatal("ambiguous recorded selection")
				}
				seenSelections[string(key)] = true
				m := c.Expected
				if !reflect.DeepEqual(m.Selection, c.Input.Selection) || !reflect.DeepEqual(m.Meta, c.Input.Meta) {
					t.Fatal("input/output metadata or selection differs")
				}
				if m.Meta.ContractVersion != contract.Version || m.Meta.Source != contract.SourceFixture || m.Meta.FetchedAt.IsZero() {
					t.Fatal("missing version/source/timestamp")
				}
				if !m.Meta.Completeness.Complete() && len(m.Meta.Warnings) == 0 {
					t.Fatal("incomplete graph looks complete")
				}
				counts := contract.Counts{}
				nodes := map[contract.ID]contract.Node{}
				for _, n := range m.Nodes {
					if n.Issue != nil && n.Issue.UpdatedAt.After(m.Meta.FetchedAt) {
						t.Fatal("fixture issue is newer than its represented snapshot", n.ID)
					}
					if _, ok := nodes[n.ID]; ok {
						t.Fatal("duplicate node", n.ID)
					}
					nodes[n.ID] = n
					if _, ok := c.Positions[n.ID]; !ok {
						t.Fatal("missing preview position", n.ID)
					}
					switch n.Scope {
					case contract.ScopePrimary:
						counts.Primary++
						if n.Issue == nil || n.Issue.Archived || n.Issue.TeamID != s.TeamID || n.Issue.ProjectID == nil || *n.Issue.ProjectID != s.ProjectID {
							t.Fatal("primary outside scope", n.ID)
						}
						if !m.Meta.Completeness.Complete() && n.Readiness.Status == contract.ReadinessClear {
							t.Fatal("partial evidence marked clear", n.ID)
						}
					case contract.ScopeContext:
						counts.Context++
						if n.Issue == nil || len(n.ContextReasons) == 0 || n.Readiness.Status != contract.ReadinessNotApplicable {
							t.Fatal("invalid context", n.ID)
						}
					case contract.ScopeUnavailable:
						counts.Unavailable++
						if n.Issue != nil || n.UnavailableReason == nil || n.Readiness.Status != contract.ReadinessNotApplicable {
							t.Fatal("invalid unavailable node", n.ID)
						}
					default:
						t.Fatal("unknown scope", n.Scope)
					}
				}
				if counts != m.Counts {
					t.Fatalf("counts: %+v != %+v", counts, m.Counts)
				}
				edges := map[string]contract.Edge{}
				for _, e := range m.Edges {
					if _, ok := edges[e.ID]; ok {
						t.Fatal("duplicate edge", e.ID)
					}
					edges[e.ID] = e
					if e.ID != string(e.Source)+"->"+string(e.Target) || nodes[e.Source].ID == "" || nodes[e.Target].ID == "" || len(e.RelationIDs) == 0 {
						t.Fatal("invalid edge", e)
					}
					if nodes[e.Source].Scope != contract.ScopePrimary && nodes[e.Target].Scope != contract.ScopePrimary {
						t.Fatal("recursive context edge", e.ID)
					}
					for _, rid := range e.RelationIDs {
						found := false
						for _, r := range c.Input.Relations {
							if r.ID == rid && r.Type == contract.RelationBlocks && r.IssueID == e.Source && r.RelatedIssueID == e.Target {
								found = true
							}
						}
						if !found {
							t.Fatal("edge lacks correctly directed blocking evidence", e.ID, rid)
						}
					}
				}
				for _, n := range m.Nodes {
					for _, id := range append(slices.Clone(n.Readiness.BlockerIDs), n.Readiness.AttentionIDs...) {
						if _, ok := edges[string(id)+"->"+string(n.ID)]; !ok {
							t.Fatal("readiness lacks incoming edge", n.ID, id)
						}
					}
				}
				for _, cycle := range m.Cycles {
					for _, id := range cycle.EdgeIDs {
						e, ok := edges[id]
						if !ok || !slices.Contains(cycle.NodeIDs, e.Source) || !slices.Contains(cycle.NodeIDs, e.Target) {
							t.Fatal("invalid cycle", cycle)
						}
					}
				}
			}
		})
	}
}

// Browser collections are always []/{}; null is reserved for documented pointers.
func assertCollections(t *testing.T, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			assertCollections(t, v.Elem())
		}
	case reflect.Slice:
		if v.IsNil() {
			t.Fatalf("nil collection %s", v.Type())
		}
		for i := 0; i < v.Len(); i++ {
			assertCollections(t, v.Index(i))
		}
	case reflect.Map:
		if v.IsNil() {
			t.Fatalf("nil map %s", v.Type())
		}
		for _, key := range v.MapKeys() {
			assertCollections(t, v.MapIndex(key))
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				assertCollections(t, v.Field(i))
			}
		}
	}
}
func TestRecordedOracles(t *testing.T) {
	for _, tt := range []struct {
		name           string
		primary, edges int
	}{
		{"reference", 26, 56},
		{"showcase", 27, 32},
		{"no-milestone", 3, 0},
		{"shared-project", 1, 1},
		{"isolated", 3, 0},
		{"empty", 0, 0},
		{"duplicate-inverse", 3, 1},
		{"external-unreadable", 1, 3},
		{"workflow-states", 6, 4},
		{"cycles", 4, 4},
		{"partial", 2, 1},
		{"stale", 1, 0},
		{"tied-chains", 5, 4},
		{"large", 500, 2000},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, err := Read(tt.name)
			if err != nil {
				t.Fatal(err)
			}
			m := f.Cases[0].Expected
			if m.Counts.Primary != tt.primary || len(m.Edges) != tt.edges {
				t.Fatal("recorded oracle changed")
			}
		})
	}
}
func TestLargeDeterministic(t *testing.T) {
	a, b := Large(), Large()
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	if !bytes.Equal(aj, bj) {
		t.Fatal("generator is not deterministic")
	}
	m := a.Cases[0].Expected
	for i, n := range m.Nodes {
		want := 4
		if i < 20 {
			want = 0
		} else if i < 100 {
			want = 5
		}
		if len(n.Readiness.BlockerIDs) != want {
			t.Fatal("wrong indegree", i)
		}
	}
}
func TestServiceRecordedSelectionsAndIsolation(t *testing.T) {
	s, _ := NewService("no-milestone")
	f, _ := Read("no-milestone")
	for _, c := range f.Cases {
		got, err := s.Map(context.Background(), contract.MapRequest{Selection: c.Input.Selection, Refresh: true})
		if err != nil || !reflect.DeepEqual(got, c.Expected) {
			t.Fatal("recorded response mismatch", c.Name, err)
		}
	}
	req := contract.MapRequest{Selection: f.Cases[0].Input.Selection}
	first, _ := s.Map(context.Background(), req)
	first.Nodes[0].Issue.Title = "changed"
	second, _ := s.Map(context.Background(), req)
	if second.Nodes[0].Issue.Title == "changed" {
		t.Fatal("response aliases fixture")
	}
	req.Selection.TeamID = "other"
	if _, err := s.Map(context.Background(), req); err != contract.ErrFixtureSelection {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Teams(ctx); err != context.Canceled {
		t.Fatal(err)
	}
}
