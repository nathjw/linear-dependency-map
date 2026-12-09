package linear

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

const teamsQuery = `query LDMTeams($first: Int!, $after: String) { teams(first: $first, after: $after) { nodes { id key name } ` + pageFields + ` } }`
const projectsQuery = `query LDMProjects($id: String!, $first: Int!, $after: String) { team(id: $id) { projects(first: $first, after: $after) { nodes { id name status { id name type color position } teams(first: 10) { nodes { id } ` + pageFields + ` } } ` + pageFields + ` } } }`
const projectTeamsQuery = `query LDMProjectTeams($id: String!, $first: Int!, $after: String) { project(id: $id) { teams(first: $first, after: $after) { nodes { id } ` + pageFields + ` } } }`
const milestonesQuery = `query LDMMilestones($id: String!, $first: Int!, $after: String) { project(id: $id) { projectMilestones(first: $first, after: $after) { nodes { id name sortOrder project { id } } ` + pageFields + ` } } }`

type reference struct {
	ID contract.ID `json:"id"`
}

func (c *Client) Identity(ctx context.Context) (contract.Response[contract.Identity], error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var data struct {
		Viewer       contract.Person    `json:"viewer"`
		Organization contract.Workspace `json:"organization"`
	}
	err := c.query(ctx, `query LDMIdentity { viewer { id name } organization { id name } }`, nil, &data)
	result := contract.Response[contract.Identity]{Meta: metadata(true), Data: contract.Identity{User: data.Viewer, Workspace: data.Organization}}
	if err != nil {
		return result, err
	}
	if !contract.ValidID(data.Viewer.ID) || !contract.ValidID(data.Organization.ID) || data.Viewer.Name == "" || data.Organization.Name == "" {
		return result, ErrRequest
	}
	finishMeta(&result.Meta)
	return result, nil
}
func selectorResult[T any](nodes []T, complete bool, err error) (contract.Response[[]T], error) {
	result := contract.Response[[]T]{Meta: metadata(complete), Data: nodes}
	if errors.Is(err, ErrRejected) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return result, err
	}
	if !complete {
		if len(nodes) == 0 {
			if err == nil {
				err = errPartial
			}
			return result, err
		}
		result.Meta.Warnings = append(result.Meta.Warnings, warning("selectors_incomplete", "Some selector data could not be loaded."))
	}
	finishMeta(&result.Meta)
	return result, nil
}
func (c *Client) Teams(ctx context.Context) (contract.Response[[]contract.Team], error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	nodes, complete, err := pages[contract.Team](ctx, c, teamsQuery, nil, "teams")
	valid := []contract.Team{}
	seen := map[contract.ID]bool{}
	for _, n := range nodes {
		if !contract.ValidID(n.ID) || n.Name == "" || n.Key == "" {
			complete = false
			continue
		}
		if !seen[n.ID] {
			valid = append(valid, n)
			seen[n.ID] = true
		}
	}
	return selectorResult(valid, complete, err)
}
func (c *Client) Projects(ctx context.Context, team contract.ID) (contract.Response[[]contract.Project], error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if !contract.ValidID(team) {
		return contract.Response[[]contract.Project]{}, ErrSelection
	}
	type project struct {
		contract.Project
		Teams *connection[reference] `json:"teams"`
	}
	nodes, complete, err := pages[project](ctx, c, projectsQuery, map[string]any{"id": team}, "team", "projects")
	if errors.Is(err, ErrRejected) {
		return contract.Response[[]contract.Project]{}, err
	}
	if ctx.Err() != nil {
		return contract.Response[[]contract.Project]{}, ctx.Err()
	}
	valid := []contract.Project{}
	seen := map[contract.ID]bool{}
	type memberships struct {
		nodes    []reference
		complete bool
	}
	results := make([]memberships, len(nodes))
	workErr := parallel(ctx, len(nodes), func(ctx context.Context, n int) error {
		p := nodes[n]
		if !contract.ValidID(p.ID) {
			return nil
		}
		teams, ok, e := connectionPages[reference](ctx, c, projectTeamsQuery, map[string]any{"id": p.ID}, p.Teams, "project", "teams")
		results[n] = memberships{teams, ok}
		if errors.Is(e, ErrRejected) {
			return e
		}
		return nil
	})
	if workErr != nil {
		return contract.Response[[]contract.Project]{}, workErr
	}
	for n, raw := range nodes {
		p := raw.Project
		if !contract.ValidID(p.ID) || p.Name == "" {
			complete = false
			continue
		}
		if seen[p.ID] {
			continue
		}
		seen[p.ID] = true
		complete = complete && results[n].complete
		p.TeamIDs = []contract.ID{}
		for _, t := range results[n].nodes {
			if !contract.ValidID(t.ID) {
				complete = false
				continue
			}
			p.TeamIDs = append(p.TeamIDs, t.ID)
		}
		slices.Sort(p.TeamIDs)
		p.TeamIDs = slices.Compact(p.TeamIDs)
		if !slices.Contains(p.TeamIDs, team) {
			complete = false
		}
		valid = append(valid, p)
	}
	if ctx.Err() != nil {
		return contract.Response[[]contract.Project]{}, ctx.Err()
	}
	return selectorResult(valid, complete, err)
}
func (c *Client) Milestones(ctx context.Context, project contract.ID) (contract.Response[[]contract.Milestone], error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if !contract.ValidID(project) {
		return contract.Response[[]contract.Milestone]{}, ErrSelection
	}
	type milestone struct {
		ID        contract.ID `json:"id"`
		Name      string      `json:"name"`
		SortOrder float64     `json:"sortOrder"`
		Project   *reference  `json:"project"`
	}
	nodes, complete, err := pages[milestone](ctx, c, milestonesQuery, map[string]any{"id": project}, "project", "projectMilestones")
	valid := []contract.Milestone{}
	seen := map[contract.ID]bool{}
	for _, n := range nodes {
		if !contract.ValidID(n.ID) || n.Name == "" || n.Project == nil || n.Project.ID != project {
			complete = false
			continue
		}
		if !seen[n.ID] {
			valid = append(valid, contract.Milestone{ID: n.ID, Name: n.Name, ProjectID: n.Project.ID, SortOrder: n.SortOrder})
			seen[n.ID] = true
		}
	}
	slices.SortStableFunc(valid, func(a, b contract.Milestone) int { return cmp.Compare(a.SortOrder, b.SortOrder) })
	return selectorResult(valid, complete, err)
}
func (c *Client) validateSelection(ctx context.Context, s contract.Selection) error {
	teams, err := c.Teams(ctx)
	if err != nil {
		return err
	}
	if !teams.Meta.Completeness.Complete() {
		return errPartial
	}
	if !slices.ContainsFunc(teams.Data, func(t contract.Team) bool { return t.ID == s.TeamID }) {
		return ErrSelection
	}
	// Validate only the chosen project's membership, not every project in the team.
	members, complete, err := pages[reference](ctx, c, projectTeamsQuery, map[string]any{"id": s.ProjectID}, "project", "teams")
	if err != nil {
		return err
	}
	if !complete {
		return errPartial
	}
	if !slices.ContainsFunc(members, func(t reference) bool { return t.ID == s.TeamID }) {
		return ErrSelection
	}
	if s.Milestones.Mode == contract.MilestonesAll {
		return nil
	}
	milestones, err := c.Milestones(ctx, s.ProjectID)
	if err != nil {
		return err
	}
	if !milestones.Meta.Completeness.Complete() {
		return errPartial
	}
	for _, id := range s.Milestones.IDs {
		if !slices.ContainsFunc(milestones.Data, func(m contract.Milestone) bool { return m.ID == id }) {
			return ErrSelection
		}
	}
	return nil
}
