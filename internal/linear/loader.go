package linear

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

const issueFields = `id identifier title url team { id } project { id } projectMilestone { id } state { id name type color } assignee { id name } archivedAt updatedAt`
const relationFields = `id type issue { id } relatedIssue { id }`

// Small nested pages avoid a per-issue request for ordinary dependency counts,
// while bounding query complexity. Overflow pages are loaded independently.
const initialRelations = `relations(first: 10) { nodes { ` + relationFields + ` } ` + pageFields + ` } inverseRelations(first: 10) { nodes { ` + relationFields + ` } ` + pageFields + ` }`
const issuesQuery = `query LDMIssues($filter: IssueFilter!, $first: Int!, $after: String) { issues(filter: $filter, includeArchived: false, first: $first, after: $after) { nodes { ` + issueFields + ` ` + initialRelations + ` } ` + pageFields + ` } }`
const endpointQuery = `query LDMEndpoint($id: String!) { issue(id: $id) { ` + issueFields + ` } }`
const relationsQuery = `query LDMRelations($id: String!, $first: Int!, $after: String) { issue(id: $id) { relations(first: $first, after: $after) { nodes { id type issue { id } relatedIssue { id } } ` + pageFields + ` } } }`
const inverseQuery = `query LDMInverseRelations($id: String!, $first: Int!, $after: String) { issue(id: $id) { inverseRelations(first: $first, after: $after) { nodes { id type issue { id } relatedIssue { id } } ` + pageFields + ` } } }`

type rawIssue struct {
	ID               contract.ID              `json:"id"`
	Identifier       string                   `json:"identifier"`
	Title            string                   `json:"title"`
	URL              string                   `json:"url"`
	Team             *reference               `json:"team"`
	Project          *reference               `json:"project"`
	ProjectMilestone *reference               `json:"projectMilestone"`
	State            *contract.WorkflowState  `json:"state"`
	Assignee         *contract.Person         `json:"assignee"`
	ArchivedAt       *time.Time               `json:"archivedAt"`
	UpdatedAt        time.Time                `json:"updatedAt"`
	Relations        *connection[rawRelation] `json:"relations"`
	InverseRelations *connection[rawRelation] `json:"inverseRelations"`
	fieldsComplete   bool
}

func (i *rawIssue) UnmarshalJSON(b []byte) error {
	type plain rawIssue
	var value plain
	if err := json.Unmarshal(b, &value); err != nil {
		return err
	}
	*i = rawIssue(value)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(b, &fields); err != nil {
		return err
	}
	i.fieldsComplete = true
	for _, name := range []string{"id", "identifier", "title", "url", "team", "project", "projectMilestone", "state", "assignee", "archivedAt", "updatedAt"} {
		if _, ok := fields[name]; !ok {
			i.fieldsComplete = false
		}
	}
	return nil
}
func (i rawIssue) issue() (contract.Issue, bool) {
	result := contract.Issue{ID: i.ID, Identifier: i.Identifier, Title: i.Title, URL: i.URL, Assignee: i.Assignee, Archived: i.ArchivedAt != nil, UpdatedAt: i.UpdatedAt}
	if i.Team != nil {
		result.TeamID = i.Team.ID
	}
	if i.Project != nil {
		id := i.Project.ID
		result.ProjectID = &id
	}
	if i.ProjectMilestone != nil {
		id := i.ProjectMilestone.ID
		result.MilestoneID = &id
	}
	if i.State != nil {
		result.State = *i.State
	}
	complete := i.fieldsComplete && contract.ValidID(i.ID) && contract.ValidID(result.TeamID) && i.Identifier != "" && i.Title != "" && i.URL != "" && !i.UpdatedAt.IsZero() && i.State != nil && contract.ValidID(i.State.ID) && i.State.Name != "" && i.State.Type != "" && i.State.Color != ""
	if i.Project != nil && !contract.ValidID(i.Project.ID) {
		complete = false
	}
	if i.ProjectMilestone != nil && !contract.ValidID(i.ProjectMilestone.ID) {
		complete = false
	}
	if i.Assignee != nil && (!contract.ValidID(i.Assignee.ID) || i.Assignee.Name == "") {
		complete = false
	}
	return result, complete
}

type rawRelation struct {
	ID           contract.ID           `json:"id"`
	Type         contract.RelationType `json:"type"`
	Issue        *reference            `json:"issue"`
	RelatedIssue *reference            `json:"relatedIssue"`
}

func issueFilter(s contract.Selection) map[string]any {
	filter := map[string]any{"team": map[string]any{"id": map[string]any{"eq": s.TeamID}}, "project": map[string]any{"id": map[string]any{"eq": s.ProjectID}}}
	if s.Milestones.Mode == contract.MilestonesExplicit {
		choices := []any{}
		if len(s.Milestones.IDs) > 0 {
			choices = append(choices, map[string]any{"projectMilestone": map[string]any{"id": map[string]any{"in": s.Milestones.IDs}}})
		}
		if s.Milestones.IncludeNoMilestone {
			choices = append(choices, map[string]any{"projectMilestone": map[string]any{"null": true}})
		}
		filter["or"] = choices
	}
	return filter
}
func inScope(i contract.Issue, s contract.Selection) bool {
	return !i.Archived && i.TeamID == s.TeamID && i.ProjectID != nil && *i.ProjectID == s.ProjectID && (s.Milestones.Mode == contract.MilestonesAll || (i.MilestoneID == nil && s.Milestones.IncludeNoMilestone) || (i.MilestoneID != nil && slices.Contains(s.Milestones.IDs, *i.MilestoneID)))
}

// Load expands exactly the selected primary issues. Only blocking neighbours
// need hydrated context; related/duplicate/hierarchy never become dependencies.
func (c *Client) Load(ctx context.Context, selection contract.Selection) (contract.GraphInput, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	s, err := contract.CanonicalSelection(selection)
	if err != nil {
		return contract.GraphInput{}, ErrSelection
	}
	identity, err := c.Identity(ctx)
	if err != nil {
		return contract.GraphInput{}, err
	}
	if err = c.validateSelection(ctx, s); err != nil {
		return contract.GraphInput{}, err
	}
	input := contract.GraphInput{Meta: metadata(true), Identity: identity.Data, Selection: s, Issues: []contract.Issue{}, Relations: []contract.Relation{}, Unavailable: []contract.UnavailableEndpoint{}, Review: contract.ReviewConfig{StateIDsByTeam: map[contract.ID][]contract.ID{}}}
	raw, complete, err := pages[rawIssue](ctx, c, issuesQuery, map[string]any{"filter": issueFilter(s)}, "issues")
	if errors.Is(err, ErrRejected) || ctx.Err() != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return input, err
	}
	if err != nil && len(raw) == 0 {
		return input, err
	}
	known := map[contract.ID]bool{}
	initial := map[contract.ID]rawIssue{}
	for _, r := range raw {
		issue, ok := r.issue()
		complete = complete && ok
		if !contract.ValidID(issue.ID) {
			continue
		}
		if !inScope(issue, s) {
			complete = false
			continue
		}
		if !known[issue.ID] {
			input.Issues = append(input.Issues, issue)
			known[issue.ID] = true
			initial[issue.ID] = r
		}
	}
	input.Meta.Completeness.Issues = complete
	if !complete {
		input.Meta.Warnings = append(input.Meta.Warnings, warning("issues_incomplete", "Some selected issue data could not be loaded."))
	}
	type relationResult struct {
		nodes    []rawRelation
		complete bool
		err      error
	}
	results := make([]relationResult, len(input.Issues)*2)
	err = parallel(ctx, len(results), func(ctx context.Context, n int) error {
		view, query := string(contract.Relations), relationsQuery
		raw := initial[input.Issues[n/2].ID]
		first := raw.Relations
		if n%2 == 1 {
			view, query = string(contract.InverseRelations), inverseQuery
			first = raw.InverseRelations
		}
		nodes, ok, e := connectionPages[rawRelation](ctx, c, query, map[string]any{"id": input.Issues[n/2].ID}, first, "issue", view)
		results[n] = relationResult{nodes, ok, e}
		if errors.Is(e, ErrRejected) {
			return e
		}
		return nil
	})
	if err != nil {
		return input, err
	}
	unavailable := map[contract.ID]bool{}
	endpoints := []contract.ID{}
	pending := map[contract.ID]bool{}
	for n, result := range results {
		anchor := input.Issues[n/2].ID
		view := contract.Relations
		if n%2 == 1 {
			view = contract.InverseRelations
		}
		ok := result.complete
		for _, r := range result.nodes {
			if !contract.ValidID(r.ID) || r.Type == "" {
				ok = false
				continue
			}
			relation := contract.Relation{ID: r.ID, Type: r.Type, ObservedVia: view}
			if r.Issue != nil && contract.ValidID(r.Issue.ID) {
				relation.IssueID = r.Issue.ID
			}
			if r.RelatedIssue != nil && contract.ValidID(r.RelatedIssue.ID) {
				relation.RelatedIssueID = r.RelatedIssue.ID
			}
			// The parent connection identifies its own endpoint even if the nested
			// field was redacted. Keep the other role as a stable unavailable ID.
			if relation.IssueID == "" && view == contract.Relations {
				relation.IssueID = anchor
			}
			if relation.RelatedIssueID == "" && view == contract.InverseRelations {
				relation.RelatedIssueID = anchor
			}
			if relation.IssueID == "" {
				relation.IssueID = contract.ID("unavailable-" + string(r.ID) + "-source")
				if r.Type == contract.RelationBlocks {
					unavailable[relation.IssueID] = true
				}
			}
			if relation.RelatedIssueID == "" {
				relation.RelatedIssueID = contract.ID("unavailable-" + string(r.ID) + "-target")
				if r.Type == contract.RelationBlocks {
					unavailable[relation.RelatedIssueID] = true
				}
			}
			if (view == contract.Relations && relation.IssueID != anchor) || (view == contract.InverseRelations && relation.RelatedIssueID != anchor) {
				ok = false
			}
			input.Relations = append(input.Relations, relation)
			if r.Type != contract.RelationBlocks {
				continue
			}
			for _, id := range []contract.ID{relation.IssueID, relation.RelatedIssueID} {
				if !known[id] && !pending[id] && !unavailable[id] {
					endpoints = append(endpoints, id)
					pending[id] = true
				}
			}
		}
		if !ok {
			input.Meta.Completeness.Relations = false
			input.Meta.Warnings = append(input.Meta.Warnings, warning("relations_incomplete", "Some dependency relations could not be loaded.", anchor))
		}
	}
	type endpointResult struct {
		issue *rawIssue
		err   error
	}
	hydrated := make([]endpointResult, len(endpoints))
	err = parallel(ctx, len(endpoints), func(ctx context.Context, n int) error {
		var data struct {
			Issue *rawIssue `json:"issue"`
		}
		e := c.query(ctx, endpointQuery, map[string]any{"id": endpoints[n]}, &data)
		hydrated[n] = endpointResult{data.Issue, e}
		// Permission denial for an individual endpoint is local missing evidence.
		// Authentication failure invalidates the whole load and stops other work.
		if errors.Is(e, ErrRejected) {
			return e
		}
		return nil
	})
	if err != nil {
		return input, err
	}
	for n, result := range hydrated {
		id := endpoints[n]
		if result.issue == nil || result.issue.ID != id {
			unavailable[id] = true
			continue
		}
		issue, ok := result.issue.issue()
		if inScope(issue, s) {
			// This endpoint was absent from the primary enumeration, but now
			// matches it. Its relation connections have not been expanded.
			input.Meta.Completeness.Relations = false
			input.Meta.Warnings = append(input.Meta.Warnings, warning("scope_changed", "An issue entered the selected scope during loading; refresh to reload its dependencies.", id))
		}
		if !ok || result.err != nil {
			input.Meta.Completeness.Endpoints = false
			input.Meta.Warnings = append(input.Meta.Warnings, warning("endpoint_incomplete", "Some context issue fields could not be loaded.", id))
		}
		input.Issues = append(input.Issues, issue)
	}
	for id := range unavailable {
		input.Meta.Completeness.Endpoints = false
		input.Unavailable = append(input.Unavailable, contract.UnavailableEndpoint{ID: id, Reason: contract.Unreadable})
		input.Meta.Warnings = append(input.Meta.Warnings, warning("unavailable_endpoint", "A dependency endpoint is unavailable.", id))
	}
	slices.SortFunc(input.Issues, func(a, b contract.Issue) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	slices.SortFunc(input.Unavailable, func(a, b contract.UnavailableEndpoint) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	input.Meta.FetchedAt = time.Now().UTC()
	finishMeta(&input.Meta)
	return input, nil
}

// Four workers bound fan-out independently of graph size. Client.slots also
// bounds all simultaneous selector/load calls sharing the credential.
func parallel(ctx context.Context, n int, work func(context.Context, int) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int)
	var wg sync.WaitGroup
	var once sync.Once
	var failure error
	for worker := 0; worker < min(4, n); worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if ctx.Err() != nil {
					return
				}
				if err := work(ctx, job); err != nil {
					once.Do(func() { failure = err; cancel() })
					return
				}
			}
		}()
	}
dispatch:
	for job := 0; job < n; job++ {
		select {
		case jobs <- job:
		case <-ctx.Done():
			break dispatch
		}
	}
	close(jobs)
	wg.Wait()
	if failure != nil {
		return failure
	}
	return ctx.Err()
}
