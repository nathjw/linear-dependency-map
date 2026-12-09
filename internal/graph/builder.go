package graph

import (
	"cmp"
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

// Builder constructs the selected graph without fetching data or analyzing it.
// Its zero value is ready for use and can be shared by concurrent requests.
type Builder struct{}

var _ contract.Builder = Builder{}

// Build retains only explicit blocking evidence touching a primary issue. Loader
// completeness is never upgraded, even when all returned records are readable.
// Malformed identities or contradictory issue records have no unambiguous graph
// representation and return an error. Conflicting relation observations retain
// their observed blocking edges with relations marked incomplete.
func (Builder) Build(ctx context.Context, input contract.GraphInput) (contract.Graph, error) {
	if err := ctx.Err(); err != nil {
		return contract.Graph{}, err
	}
	if input.Meta.ContractVersion != contract.Version {
		return contract.Graph{}, errors.New("unsupported graph input version")
	}
	selection, err := contract.CanonicalSelection(input.Selection)
	if err != nil {
		return contract.Graph{}, err
	}
	graph := contract.Graph{
		Meta: cloneMetadata(input.Meta), Selection: selection,
		Nodes: []contract.Node{}, Edges: []contract.Edge{},
	}
	issues := make(map[contract.ID]contract.Issue, len(input.Issues))
	primary := make(map[contract.ID]bool)
	nodes := make(map[contract.ID]contract.Node)
	for _, issue := range input.Issues {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, err
		}
		if !contract.ValidID(issue.ID) {
			return contract.Graph{}, errors.New("invalid issue identity")
		}
		if previous, ok := issues[issue.ID]; ok {
			if !reflect.DeepEqual(previous, issue) {
				return contract.Graph{}, errors.New("conflicting issue records")
			}
			continue
		}
		issues[issue.ID] = issue
		if len(contextReasons(issue, selection)) == 0 {
			primary[issue.ID] = true
			nodes[issue.ID] = issueNode(issue, contract.ScopePrimary, selection)
		}
	}

	unavailable := make(map[contract.ID]contract.UnavailableReason)
	for _, endpoint := range input.Unavailable {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, err
		}
		if !contract.ValidID(endpoint.ID) || (endpoint.Reason != contract.Missing && endpoint.Reason != contract.Unreadable) {
			return contract.Graph{}, errors.New("invalid unavailable endpoint")
		}
		// Prefer explicit unreadability to a generic missing observation, regardless
		// of input order. A hydrated issue below still supplies its known data.
		if unavailable[endpoint.ID] != contract.Unreadable {
			unavailable[endpoint.ID] = endpoint.Reason
		}
	}

	observations := make(map[contract.ID][]contract.Relation)
	for _, relation := range input.Relations {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, err
		}
		if relation.Type == contract.RelationBlocks && (!contract.ValidID(relation.ID) || !contract.ValidID(relation.IssueID) || !contract.ValidID(relation.RelatedIssueID)) {
			return contract.Graph{}, errors.New("invalid blocking relation identity")
		}
		observations[relation.ID] = append(observations[relation.ID], relation)
	}
	edges := make(map[string]contract.Edge)
	for _, records := range observations {
		conflict, relevant := false, false
		affected := []contract.ID{}
		first := records[0]
		for _, relation := range records {
			if err := ctx.Err(); err != nil {
				return contract.Graph{}, err
			}
			affected = append(affected, relation.IssueID, relation.RelatedIssueID)
			if relation.Type != first.Type || relation.IssueID != first.IssueID || relation.RelatedIssueID != first.RelatedIssueID {
				conflict = true
			}
			if relation.Type != contract.RelationBlocks || (!primary[relation.IssueID] && !primary[relation.RelatedIssueID]) {
				continue
			}
			relevant = true
			// ObservedVia is provenance, not direction. This also preserves
			// reciprocal edges, self-loops and cycles for the analyzer/renderer.
			id := string(relation.IssueID) + "->" + string(relation.RelatedIssueID)
			edge, ok := edges[id]
			if !ok {
				edge = contract.Edge{ID: id, Source: relation.IssueID, Target: relation.RelatedIssueID}
			}
			edge.RelationIDs = append(edge.RelationIDs, relation.ID)
			edges[id] = edge
		}
		if conflict && relevant {
			graph.Meta.Completeness.Relations = false
			graph.Meta.Warnings = append(graph.Meta.Warnings, contract.Warning{
				Code: "conflicting_relation", Message: "Conflicting observations of a dependency relation were received.", IssueIDs: affected,
			})
		}
	}

	for _, edge := range edges {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, err
		}
		edge.RelationIDs = sortedIDs(edge.RelationIDs)
		graph.Edges = append(graph.Edges, edge)
		for _, id := range []contract.ID{edge.Source, edge.Target} {
			if _, ok := nodes[id]; ok {
				continue
			}
			if issue, ok := issues[id]; ok {
				nodes[id] = issueNode(issue, contract.ScopeContext, selection)
				continue
			}
			reason, ok := unavailable[id]
			if !ok {
				reason = contract.Missing
			}
			nodes[id] = contract.Node{
				ID: id, Scope: contract.ScopeUnavailable, UnavailableReason: &reason,
				ContextReasons: []string{}, Readiness: initialReadiness(contract.ScopeUnavailable), DisplayStatus: contract.DisplayUnknown,
			}
			graph.Meta.Completeness.Endpoints = false
			if !hasEndpointWarning(graph.Meta.Warnings, id) {
				graph.Meta.Warnings = append(graph.Meta.Warnings, contract.Warning{
					Code: "unavailable_endpoint", Message: "A known dependency endpoint could not be read.", IssueIDs: []contract.ID{id},
				})
			}
		}
	}
	for _, node := range nodes {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, err
		}
		graph.Nodes = append(graph.Nodes, node)
	}
	slices.SortFunc(graph.Nodes, func(a, b contract.Node) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(graph.Edges, func(a, b contract.Edge) int { return cmp.Compare(a.ID, b.ID) })
	graph.Meta.Warnings = canonicalWarnings(graph.Meta.Warnings)
	if err := ctx.Err(); err != nil {
		return contract.Graph{}, err
	}
	return graph, nil
}

// Reasons are emitted in lexical order; an empty list means primary scope.
func contextReasons(issue contract.Issue, selection contract.Selection) []string {
	reasons := []string{}
	if issue.Archived {
		reasons = append(reasons, "archived")
	}
	if selection.Milestones.Mode == contract.MilestonesExplicit {
		matches := selection.Milestones.IncludeNoMilestone
		if issue.MilestoneID != nil {
			_, matches = slices.BinarySearch(selection.Milestones.IDs, *issue.MilestoneID)
		}
		if !matches {
			reasons = append(reasons, "milestone")
		}
	}
	if issue.ProjectID == nil || *issue.ProjectID != selection.ProjectID {
		reasons = append(reasons, "project")
	}
	if issue.TeamID != selection.TeamID {
		reasons = append(reasons, "team")
	}
	return reasons
}

func issueNode(issue contract.Issue, scope contract.NodeScope, selection contract.Selection) contract.Node {
	issue.ProjectID = clonePointer(issue.ProjectID)
	issue.MilestoneID = clonePointer(issue.MilestoneID)
	issue.Assignee = clonePointer(issue.Assignee)
	return contract.Node{
		ID: issue.ID, Scope: scope, Issue: &issue, ContextReasons: contextReasons(issue, selection),
		Readiness: initialReadiness(scope), DisplayStatus: contract.DisplayUnknown,
	}
}

func initialReadiness(scope contract.NodeScope) contract.Readiness {
	status := contract.ReadinessNotApplicable
	if scope == contract.ScopePrimary {
		status = contract.ReadinessUnknown
	}
	return contract.Readiness{Status: status, BlockerIDs: []contract.ID{}, AttentionIDs: []contract.ID{}, Reasons: []string{}}
}

func clonePointer[T any](p *T) *T {
	if p == nil {
		return nil
	}
	copy := *p
	return &copy
}

func sortedIDs(ids []contract.ID) []contract.ID {
	copy := append([]contract.ID{}, ids...)
	slices.Sort(copy)
	return slices.Compact(copy)
}

func cloneMetadata(meta contract.Metadata) contract.Metadata {
	meta.LastSuccessfulAt = clonePointer(meta.LastSuccessfulAt)
	meta.Warnings = canonicalWarnings(meta.Warnings)
	return meta
}

func canonicalWarnings(warnings []contract.Warning) []contract.Warning {
	copy := append([]contract.Warning{}, warnings...)
	for i := range copy {
		copy[i].IssueIDs = sortedIDs(copy[i].IssueIDs)
	}
	compare := func(a, b contract.Warning) int {
		if c := cmp.Compare(a.Code, b.Code); c != 0 {
			return c
		}
		if c := cmp.Compare(a.Message, b.Message); c != 0 {
			return c
		}
		return slices.Compare(a.IssueIDs, b.IssueIDs)
	}
	slices.SortFunc(copy, compare)
	return slices.CompactFunc(copy, func(a, b contract.Warning) bool { return compare(a, b) == 0 })
}

func hasEndpointWarning(warnings []contract.Warning, id contract.ID) bool {
	for _, warning := range warnings {
		if warning.Code == "unavailable_endpoint" && slices.Contains(warning.IssueIDs, id) {
			return true
		}
	}
	return false
}
