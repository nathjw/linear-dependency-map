package linear

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

type queryRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

func fakeClient(t *testing.T, handler func(http.ResponseWriter, queryRequest)) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Method != "POST" || r.Header.Get("Authorization") != "lin_api_CANARY" || r.Header.Get("Content-Type") != "application/json" || strings.Contains(string(body), "lin_api_CANARY") {
			t.Error("credential/request boundary")
		}
		var request queryRequest
		if json.Unmarshal(body, &request) != nil || !strings.HasPrefix(request.Query, "query LDM") || strings.Contains(request.Query, "mutation") {
			t.Error("not a read-only bounded query")
		}
		handler(w, request)
	}))
	t.Cleanup(server.Close)
	client, err := NewClient([]byte("lin_api_CANARY"), ClientOptions{HTTP: server.Client(), Endpoint: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}
func connectionJSON(nodes any, cursor string) map[string]any {
	var end any
	if cursor != "" {
		end = cursor
	}
	return map[string]any{"nodes": nodes, "pageInfo": map[string]any{"hasNextPage": cursor != "", "endCursor": end}}
}
func respond(w http.ResponseWriter, data any) {
	_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
}
func rawTestIssue(id, team, state string, milestone any) map[string]any {
	return map[string]any{"id": id, "identifier": "ENG-" + id, "title": "Issue " + id, "url": "https://linear.app/test/issue/ENG-" + id, "team": map[string]any{"id": team}, "project": map[string]any{"id": "project"}, "projectMilestone": milestone, "state": map[string]any{"id": "state-" + state, "name": "Original " + state, "type": state, "color": "#aabbcc"}, "assignee": nil, "archivedAt": nil, "updatedAt": "2026-12-09T01:02:03Z"}
}
func relation(id, kind, source, target string) map[string]any {
	var a, b any
	if source != "" {
		a = map[string]any{"id": source}
	}
	if target != "" {
		b = map[string]any{"id": target}
	}
	return map[string]any{"id": id, "type": kind, "issue": a, "relatedIssue": b}
}
func selection() contract.Selection {
	return contract.Selection{TeamID: "team", ProjectID: "project", Milestones: contract.MilestoneSelection{Mode: contract.MilestonesAll, IDs: []contract.ID{}, IncludeNoMilestone: true}}
}

// selectorFixture deliberately puts required selection IDs and shared-project
// membership beyond page one. It also exposes two projects and two milestones.
func selectorFixture(t *testing.T, w http.ResponseWriter, r queryRequest) bool {
	t.Helper()
	if strings.Contains(r.Query, "LDMIdentity") {
		fmt.Fprint(w, identityJSON)
		return true
	}
	if r.Variables["first"] != float64(pageSize) {
		t.Errorf("unbounded connection: %v", r.Variables)
	}
	after, _ := r.Variables["after"].(string)
	switch {
	case strings.Contains(r.Query, "LDMTeams("):
		nodes := []contract.Team{{ID: "other", Key: "OTH", Name: "Other"}}
		cursor := "team-page-2"
		if after != "" {
			nodes = []contract.Team{{ID: "team", Key: "ENG", Name: "Engineering"}}
			cursor = ""
		}
		respond(w, map[string]any{"teams": connectionJSON(nodes, cursor)})
	case strings.Contains(r.Query, "LDMProjects("):
		id, cursor := "other-project", "project-page-2"
		if after != "" {
			id, cursor = "project", ""
		}
		respond(w, map[string]any{"team": map[string]any{"projects": connectionJSON([]any{map[string]any{"id": id, "name": "Shared project"}}, cursor)}})
	case strings.Contains(r.Query, "LDMProjectTeams("):
		if r.Variables["id"] == "gone" {
			respond(w, map[string]any{"project": map[string]any{"teams": connectionJSON([]any{}, "")}})
			return true
		}
		id, cursor := "other", "membership-page-2"
		if after != "" {
			id, cursor = "team", ""
		}
		respond(w, map[string]any{"project": map[string]any{"teams": connectionJSON([]any{map[string]any{"id": id}}, cursor)}})
	case strings.Contains(r.Query, "LDMMilestones("):
		id, cursor := "m1", "milestone-page-2"
		if after != "" {
			id, cursor = "m2", ""
		}
		respond(w, map[string]any{"project": map[string]any{"projectMilestones": connectionJSON([]any{map[string]any{"id": id, "name": "Milestone " + id, "project": map[string]any{"id": "project"}}}, cursor)}})
	default:
		return false
	}
	return true
}
func TestSelectorsPaginateEveryConnection(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		if !selectorFixture(t, w, r) {
			t.Error("unexpected operation")
		}
	})
	ctx := context.Background()
	identity, err := c.Identity(ctx)
	if err != nil || identity.Data.User.ID != "user-1" {
		t.Fatal(identity, err)
	}
	teams, err := c.Teams(ctx)
	if err != nil || len(teams.Data) != 2 || !teams.Meta.Completeness.Complete() {
		t.Fatal(teams, err)
	}
	projects, err := c.Projects(ctx, "team")
	if err != nil || len(projects.Data) != 2 || !reflect.DeepEqual(projects.Data[1].TeamIDs, []contract.ID{"other", "team"}) {
		t.Fatal(projects, err)
	}
	milestones, err := c.Milestones(ctx, "project")
	if err != nil || len(milestones.Data) != 2 || milestones.Data[1].ID != "m2" {
		t.Fatal(milestones, err)
	}
}
func TestLoadPaginationBothDirectionsContextAndIsolated(t *testing.T) {
	var mu sync.Mutex
	expanded := []string{}
	hydrated := []string{}
	c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
		if strings.Contains(r.Query, "LDMEndpoint(") {
			id := r.Variables["id"].(string)
			mu.Lock()
			hydrated = append(hydrated, id)
			mu.Unlock()
			if id == "unreadable" {
				respond(w, map[string]any{"issue": nil})
				return
			}
			issue := rawTestIssue(id, "other", "started", nil)
			issue["archivedAt"] = "2026-01-01T00:00:00Z"
			respond(w, map[string]any{"issue": issue})
			return
		}
		if selectorFixture(t, w, r) {
			return
		}
		after, _ := r.Variables["after"].(string)
		switch {
		case strings.Contains(r.Query, "LDMIssues("):
			if !strings.Contains(r.Query, "includeArchived: false") {
				t.Error("archives not excluded")
			}
			want := map[string]any{"team": map[string]any{"id": map[string]any{"eq": "team"}}, "project": map[string]any{"id": map[string]any{"eq": "project"}}}
			if !reflect.DeepEqual(r.Variables["filter"], want) {
				t.Error("unscoped primary query", r.Variables)
			}
			issues := []any{rawTestIssue("a", "team", "completed", map[string]any{"id": "m1"}), rawTestIssue("b", "team", "canceled", nil)}
			cursor := "issue-page-2"
			if after != "" {
				issues = []any{rawTestIssue("c", "team", "unstarted", nil), rawTestIssue("isolated", "team", "new-state-type", nil)}
				cursor = ""
			}
			respond(w, map[string]any{"issues": connectionJSON(issues, cursor)})
		default:
			id := r.Variables["id"].(string)
			if !slices.Contains([]string{"a", "b", "c", "isolated"}, id) {
				t.Error("recursive expansion", id)
			}
			mu.Lock()
			expanded = append(expanded, id)
			mu.Unlock()
			view := "relations"
			if strings.Contains(r.Query, "LDMInverseRelations") {
				view = "inverseRelations"
			}
			rows := []any{}
			cursor := ""
			if id == "a" && view == "relations" {
				if after == "" {
					rows = append(rows, relation("r1", "blocks", "a", "b"))
					cursor = "out-page-2"
				} else {
					rows = append(rows, relation("r2", "blocks", "a", "external"), relation("related", "related", "a", "ignore-related"), relation("duplicate", "duplicate", "a", "ignore-duplicate"))
				}
			}
			if id == "b" && view == "inverseRelations" {
				rows = append(rows, relation("r1", "blocks", "a", "b"))
			}
			if id == "c" && view == "inverseRelations" {
				if after == "" {
					rows = append(rows, relation("r3", "blocks", "external", "c"))
					cursor = "in-page-2"
				} else {
					rows = append(rows, relation("r4", "blocks", "unreadable", "c"), relation("r5", "blocks", "", "c"))
				}
			}
			respond(w, map[string]any{"issue": map[string]any{view: connectionJSON(rows, cursor)}})
		}
	})
	got, err := c.Load(context.Background(), selection())
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Issues) != 5 || len(got.Relations) != 8 || len(got.Unavailable) != 2 || got.Meta.Completeness.Complete() || !got.Meta.Completeness.Issues || !got.Meta.Completeness.Relations || got.Meta.LastSuccessfulAt != nil {
		t.Fatalf("unexpected input: %+v", got)
	}
	for _, r := range got.Relations {
		if r.ID == "r1" && (r.IssueID != "a" || r.RelatedIssueID != "b") {
			t.Fatal("inverse view reversed direction")
		}
	}
	isolated := got.Issues[slices.IndexFunc(got.Issues, func(i contract.Issue) bool { return i.ID == "isolated" })]
	if isolated.State.Type != "new-state-type" || isolated.State.Name != "Original new-state-type" {
		t.Fatal("raw status changed")
	}
	if len(expanded) != 10 || len(hydrated) != 2 {
		t.Fatal(expanded, hydrated)
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), "lin_api_CANARY") {
		t.Fatal("credential in browser data")
	}
}
func TestMilestoneScopeAndEmptySets(t *testing.T) {
	for _, tc := range []struct {
		name       string
		milestones contract.MilestoneSelection
		wantFilter string
	}{
		{"all", selection().Milestones, `{"team":{"id":{"eq":"team"}},"project":{"id":{"eq":"project"}}}`},
		{"no milestone", contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{}, IncludeNoMilestone: true}, `{"team":{"id":{"eq":"team"}},"project":{"id":{"eq":"project"}},"or":[{"projectMilestone":{"null":true}}]}`},
		{"multiple plus none", contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m2", "m1"}, IncludeNoMilestone: true}, `{"team":{"id":{"eq":"team"}},"project":{"id":{"eq":"project"}},"or":[{"projectMilestone":{"id":{"in":["m1","m2"]}}},{"projectMilestone":{"null":true}}]}`},
		{"only milestone", contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"m2"}}, `{"team":{"id":{"eq":"team"}},"project":{"id":{"eq":"project"}},"or":[{"projectMilestone":{"id":{"in":["m2"]}}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
				if selectorFixture(t, w, r) {
					return
				}
				var want any
				_ = json.Unmarshal([]byte(tc.wantFilter), &want)
				if !strings.Contains(r.Query, "LDMIssues") || !reflect.DeepEqual(r.Variables["filter"], want) {
					t.Error("incorrect scoped query", r)
				}
				respond(w, map[string]any{"issues": connectionJSON([]any{}, "")})
			})
			s := selection()
			s.Milestones = tc.milestones
			got, err := c.Load(context.Background(), s)
			if err != nil || !got.Meta.Completeness.Complete() || got.Meta.LastSuccessfulAt == nil || len(got.Issues) != 0 || got.Issues == nil || got.Relations == nil || got.Unavailable == nil {
				t.Fatal(got, err)
			}
		})
	}
}
func TestMembershipRevalidatedBeforeIssues(t *testing.T) {
	for _, change := range []func(*contract.Selection){func(s *contract.Selection) { s.TeamID = "gone" }, func(s *contract.Selection) { s.ProjectID = "gone" }, func(s *contract.Selection) {
		s.Milestones = contract.MilestoneSelection{Mode: contract.MilestonesExplicit, IDs: []contract.ID{"gone"}}
	}} {
		c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
			if !selectorFixture(t, w, r) {
				t.Error("queried invalid primary scope")
			}
		})
		s := selection()
		change(&s)
		if _, err := c.Load(context.Background(), s); !errors.Is(err, ErrSelection) {
			t.Fatal(err)
		}
	}
}
func TestMissingIssueFieldsAndRelationPagesStayPartial(t *testing.T) {
	for _, problem := range []string{"missing-state", "missing-nullable", "graphql-issues", "permission-issues", "relation-page-error", "repeated-cursor", "missing-page-info", "null-relation"} {
		t.Run(problem, func(t *testing.T) {
			c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
				if selectorFixture(t, w, r) {
					return
				}
				if strings.Contains(r.Query, "LDMIssues") {
					issue := rawTestIssue("a", "team", "started", nil)
					if problem == "missing-state" {
						issue["state"] = nil
					}
					if problem == "missing-nullable" {
						delete(issue, "projectMilestone")
					}
					data := map[string]any{"issues": connectionJSON([]any{issue}, "")}
					if problem == "graphql-issues" || problem == "permission-issues" {
						code := "INTERNAL_ERROR"
						if problem == "permission-issues" {
							code = "FORBIDDEN"
						}
						_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "errors": []any{map[string]any{"message": "lin_api_CANARY", "extensions": map[string]any{"code": code}}}})
						return
					}
					respond(w, data)
					return
				}
				if strings.Contains(r.Query, "LDMRelations") {
					if r.Variables["after"] != nil && problem == "relation-page-error" {
						w.WriteHeader(500)
						fmt.Fprint(w, "lin_api_CANARY")
						return
					}
					page := connectionJSON([]any{}, "")
					if problem == "relation-page-error" || problem == "repeated-cursor" {
						page = connectionJSON([]any{}, "repeat")
					}
					if problem == "missing-page-info" {
						delete(page, "pageInfo")
					}
					if problem == "null-relation" {
						page = connectionJSON([]any{nil}, "")
					}
					respond(w, map[string]any{"issue": map[string]any{"relations": page}})
					return
				}
				respond(w, map[string]any{"issue": map[string]any{"inverseRelations": connectionJSON([]any{}, "")}})
			})
			got, err := c.Load(context.Background(), selection())
			if err != nil || got.Meta.Completeness.Complete() || len(got.Meta.Warnings) == 0 || got.Meta.LastSuccessfulAt != nil || len(got.Issues) != 1 {
				t.Fatal(got, err)
			}
		})
	}
}

func TestArchivedPrimaryAndIssueMovingIntoScope(t *testing.T) {
	for _, moving := range []bool{false, true} {
		t.Run(fmt.Sprint(moving), func(t *testing.T) {
			c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
				if strings.Contains(r.Query, "LDMEndpoint") {
					respond(w, map[string]any{"issue": rawTestIssue("new-primary", "team", "started", nil)})
					return
				}
				if selectorFixture(t, w, r) {
					return
				}
				if strings.Contains(r.Query, "LDMIssues") {
					rows := []any{rawTestIssue("a", "team", "started", nil)}
					if !moving {
						archived := rawTestIssue("archived", "team", "completed", nil)
						archived["archivedAt"] = "2026-01-01T00:00:00Z"
						rows = append(rows, archived)
					}
					respond(w, map[string]any{"issues": connectionJSON(rows, "")})
					return
				}
				view := "relations"
				if strings.Contains(r.Query, "LDMInverseRelations") {
					view = "inverseRelations"
				}
				rows := []any{}
				if moving && view == "relations" {
					rows = append(rows, relation("r", "blocks", "a", "new-primary"))
				}
				if r.Variables["id"] != "a" {
					t.Error("expanded non-primary issue")
				}
				respond(w, map[string]any{"issue": map[string]any{view: connectionJSON(rows, "")}})
			})
			got, err := c.Load(context.Background(), selection())
			if err != nil || got.Meta.Completeness.Complete() {
				t.Fatal(got, err)
			}
			for _, issue := range got.Issues {
				if issue.ID == "archived" {
					t.Fatal("archived primary included")
				}
			}
			if moving && (got.Meta.Completeness.Relations || len(got.Issues) != 2) {
				t.Fatal(got)
			}
		})
	}
}
func TestSelectorPartialSuccessAndMalformedPagination(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(fmt.Sprint(missing), func(t *testing.T) {
			c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
				page := connectionJSON([]any{map[string]any{"id": "team", "key": "ENG", "name": "Engineering"}}, "")
				data := map[string]any{"teams": page}
				if missing {
					page["pageInfo"] = map[string]any{"endCursor": nil}
					respond(w, data)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": data, "errors": []any{map[string]any{"message": "lin_api_CANARY"}}})
			})
			got, err := c.Teams(context.Background())
			if err != nil || got.Meta.Completeness.Complete() || len(got.Data) != 1 || len(got.Meta.Warnings) == 0 {
				t.Fatal(got, err)
			}
		})
	}
}

func TestEndpointPermissionIsLocalButAuthenticationStopsLoad(t *testing.T) {
	for _, status := range []int{401, 403} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			c := fakeClient(t, func(w http.ResponseWriter, r queryRequest) {
				if strings.Contains(r.Query, "LDMEndpoint") {
					w.WriteHeader(status)
					fmt.Fprint(w, "lin_api_CANARY")
					return
				}
				if selectorFixture(t, w, r) {
					return
				}
				if strings.Contains(r.Query, "LDMIssues") {
					respond(w, map[string]any{"issues": connectionJSON([]any{rawTestIssue("a", "team", "started", nil)}, "")})
					return
				}
				view := "relations"
				if strings.Contains(r.Query, "LDMInverseRelations") {
					view = "inverseRelations"
				}
				rows := []any{}
				if view == "relations" {
					rows = append(rows, relation("r", "blocks", "a", "external"))
				}
				respond(w, map[string]any{"issue": map[string]any{view: connectionJSON(rows, "")}})
			})
			got, err := c.Load(context.Background(), selection())
			if status == 401 {
				if !errors.Is(err, ErrRejected) {
					t.Fatal(err)
				}
				return
			}
			if err != nil || got.Meta.Completeness.Endpoints || len(got.Unavailable) != 1 || len(got.Issues) != 1 {
				t.Fatal(got, err)
			}
		})
	}
}
