package linear

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProjectsReuseEmbeddedMembershipAndPreserveStatus(t *testing.T) {
	var requests atomic.Int32
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		requests.Add(1)
		if !strings.Contains(r.Query, "LDMProjects(") {
			t.Errorf("unexpected per-project query: %s", r.Query)
			return
		}
		rows := []any{}
		for n := 0; n < 50; n++ {
			rows = append(rows, map[string]any{"id": fmt.Sprintf("p%d", n), "name": "Project", "status": map[string]any{"id": "status", "name": "Active", "type": "started", "color": "#abcdef", "position": 1}, "teams": connectionJSON([]any{map[string]any{"id": "team"}}, "")})
		}
		respond(w, map[string]any{"team": map[string]any{"projects": connectionJSON(rows, "")}})
	})
	got, err := c.Projects(context.Background(), "team")
	if err != nil || !got.Meta.Completeness.Complete() || len(got.Data) != 50 || requests.Load() != 1 {
		t.Fatalf("projects=%+v requests=%d err=%v", got, requests.Load(), err)
	}
	if got.Data[0].Status == nil || got.Data[0].Status.Name != "Active" || got.Data[0].TeamIDs[0] != "team" {
		t.Fatal(got.Data[0])
	}
}

func TestEmbeddedDependencyPagesAvoidPerIssueRequestsAndContinueOverflow(t *testing.T) {
	var continuation atomic.Int32
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		if strings.Contains(r.Query, "LDMProjects(") {
			t.Error("loading must validate only the selected project")
		}
		if selectorFixture(t, w, r) {
			return
		}
		switch {
		case strings.Contains(r.Query, "LDMIssues("):
			if !strings.Contains(r.Query, "relations(first: 10)") || !strings.Contains(r.Query, "inverseRelations(first: 10)") {
				t.Error("missing bounded nested connections")
			}
			rows := []any{}
			for n := 0; n < 50; n++ {
				issue := rawTestIssue(fmt.Sprint(n), "team", "unstarted", nil)
				issue["relations"] = connectionJSON([]any{}, "")
				issue["inverseRelations"] = connectionJSON([]any{}, "")
				if n == 1 {
					issue["inverseRelations"] = connectionJSON([]any{}, "inverse-next")
				}
				if n == 0 {
					issue["relations"] = connectionJSON([]any{relation("r1", "blocks", "0", "1")}, "nested-next")
				}
				rows = append(rows, issue)
			}
			respond(w, map[string]any{"issues": connectionJSON(rows, "")})
		case strings.Contains(r.Query, "LDMRelations("):
			continuation.Add(1)
			if r.Variables["id"] != "0" || r.Variables["after"] != "nested-next" {
				t.Error("restarted embedded page", r.Variables)
			}
			respond(w, map[string]any{"issue": map[string]any{"relations": connectionJSON([]any{relation("r2", "blocks", "0", "2")}, "")}})
		case strings.Contains(r.Query, "LDMInverseRelations("):
			continuation.Add(1)
			if r.Variables["id"] != "1" || r.Variables["after"] != "inverse-next" {
				t.Error("restarted inverse page", r.Variables)
			}
			respond(w, map[string]any{"issue": map[string]any{"inverseRelations": connectionJSON([]any{relation("r1", "blocks", "0", "1")}, "")}})
		default:
			t.Errorf("unexpected operation: %s", r.Query)
		}
	})
	got, err := c.Load(context.Background(), selection())
	if err != nil || len(got.Issues) != 50 || len(got.Relations) != 3 || !got.Meta.Completeness.Complete() || continuation.Load() != 2 {
		t.Fatalf("issues=%d relations=%d complete=%v continuations=%d err=%v", len(got.Issues), len(got.Relations), got.Meta.Completeness, continuation.Load(), err)
	}
}

func TestMilestonesUseLinearSortOrderAcrossPages(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		order, id, cursor := 9.5, "later", "next"
		if r.Variables["after"] != nil {
			order, id, cursor = -3.25, "earlier", ""
		}
		respond(w, map[string]any{"project": map[string]any{"projectMilestones": connectionJSON([]any{map[string]any{"id": id, "name": id, "sortOrder": order, "project": map[string]any{"id": "project"}}}, cursor)}})
	})
	got, err := c.Milestones(context.Background(), "project")
	if err != nil || len(got.Data) != 2 || got.Data[0].ID != "earlier" || got.Data[1].SortOrder != 9.5 {
		t.Fatal(got, err)
	}
}

func TestEmbeddedProjectTeamsContinueAndRetainPartialWarnings(t *testing.T) {
	for _, broken := range []bool{false, true} {
		c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
			if strings.Contains(r.Query, "LDMProjects(") {
				respond(w, map[string]any{"team": map[string]any{"projects": connectionJSON([]any{map[string]any{"id": "p", "name": "Project", "teams": connectionJSON([]any{map[string]any{"id": "team"}}, "membership-next")}}, "")}})
				return
			}
			if !strings.Contains(r.Query, "LDMProjectTeams(") || r.Variables["after"] != "membership-next" {
				t.Error("incorrect membership continuation", r)
			}
			cursor := ""
			if broken {
				cursor = "membership-next"
			}
			respond(w, map[string]any{"project": map[string]any{"teams": connectionJSON([]any{map[string]any{"id": "other"}}, cursor)}})
		})
		got, err := c.Projects(context.Background(), "team")
		if err != nil || len(got.Data) != 1 || len(got.Data[0].TeamIDs) != 2 || got.Meta.Completeness.Complete() == broken {
			t.Fatal(got, err)
		}
		if broken && (len(got.Meta.Warnings) == 0 || got.Meta.LastSuccessfulAt != nil) {
			t.Fatal("partial membership presented as complete", got)
		}
	}
}
