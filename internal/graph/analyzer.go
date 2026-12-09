package graph

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

// Analyzer derives readiness, display states, primary cycles and equal-weight
// longest chains from Builder's normalized graph. Its zero value is ready for
// concurrent use. It owns its output and never changes loader/cache objects.
type Analyzer struct{}

var _ contract.Analyzer = Analyzer{}

func (Analyzer) Analyze(ctx context.Context, input contract.Graph, review contract.ReviewConfig) (contract.MapSnapshot, error) {
	g, topology, err := prepareAnalysis(ctx, input)
	if err != nil {
		return contract.MapSnapshot{}, err
	}
	result := contract.MapSnapshot{Graph: g}
	mapping := reviewMapping(review)
	for i := range result.Nodes {
		if err := ctx.Err(); err != nil {
			return contract.MapSnapshot{}, err
		}
		node := &result.Nodes[i]
		node.Readiness = deriveReadiness(*node, result.Nodes, topology.in[i], topology.source, g.Meta.Completeness.Complete())
		node.DisplayStatus = displayStatus(*node, mapping)
		switch node.Scope {
		case contract.ScopePrimary:
			result.Counts.Primary++
		case contract.ScopeContext:
			result.Counts.Context++
		case contract.ScopeUnavailable:
			result.Counts.Unavailable++
		}
	}
	result.Cycles, err = primaryCycles(ctx, g, topology)
	if err != nil {
		return contract.MapSnapshot{}, err
	}
	result.LongestChain, err = longestChain(ctx, g, topology, len(result.Cycles) != 0)
	if err != nil {
		return contract.MapSnapshot{}, err
	}
	if err := ctx.Err(); err != nil {
		return contract.MapSnapshot{}, err
	}
	return result, nil
}

// Edge indices preserve provenance and direction throughout every traversal.
type topology struct {
	in, out        [][]int
	source, target []int
}

// Accept only a structurally valid normalized graph; silently dropping a broken
// edge here could invent a clear readiness result. Canonicalize owned copies so
// analysis also remains deterministic when the caller shuffles builder output.
func prepareAnalysis(ctx context.Context, input contract.Graph) (contract.Graph, topology, error) {
	bad := func(message string) (contract.Graph, topology, error) {
		return contract.Graph{}, topology{}, errors.New(message)
	}
	if err := ctx.Err(); err != nil {
		return contract.Graph{}, topology{}, err
	}
	if input.Meta.ContractVersion != contract.Version {
		return bad("unsupported graph version")
	}
	selection, err := contract.CanonicalSelection(input.Selection)
	if err != nil {
		return contract.Graph{}, topology{}, err
	}
	g := contract.Graph{
		Meta: cloneMetadata(input.Meta), Selection: selection,
		Nodes: append([]contract.Node{}, input.Nodes...), Edges: append([]contract.Edge{}, input.Edges...),
	}
	slices.SortFunc(g.Nodes, func(a, b contract.Node) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(g.Edges, func(a, b contract.Edge) int { return cmp.Compare(a.ID, b.ID) })
	index := make(map[contract.ID]int, len(g.Nodes))
	for i := range g.Nodes {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, topology{}, err
		}
		node := &g.Nodes[i]
		if !contract.ValidID(node.ID) {
			return bad("invalid node identity")
		}
		if _, exists := index[node.ID]; exists {
			return bad("duplicate node identity")
		}
		index[node.ID] = i
		switch node.Scope {
		case contract.ScopePrimary, contract.ScopeContext:
			if node.Issue == nil || node.Issue.ID != node.ID || node.UnavailableReason != nil {
				return bad("invalid issue node")
			}
			node.Issue = clonePointer(node.Issue)
			node.Issue.ProjectID = clonePointer(node.Issue.ProjectID)
			node.Issue.MilestoneID = clonePointer(node.Issue.MilestoneID)
			node.Issue.Assignee = clonePointer(node.Issue.Assignee)
		case contract.ScopeUnavailable:
			if node.Issue != nil || node.UnavailableReason == nil || (*node.UnavailableReason != contract.Missing && *node.UnavailableReason != contract.Unreadable) {
				return bad("invalid unavailable node")
			}
			node.UnavailableReason = clonePointer(node.UnavailableReason)
			// A placeholder is positive evidence of incompleteness, even if a
			// caller accidentally passed optimistic metadata.
			g.Meta.Completeness.Endpoints = false
		default:
			return bad("invalid node scope")
		}
		node.ContextReasons = sortedStrings(node.ContextReasons)
	}
	t := topology{in: make([][]int, len(g.Nodes)), out: make([][]int, len(g.Nodes)), source: make([]int, len(g.Edges)), target: make([]int, len(g.Edges))}
	for i := range g.Edges {
		if err := ctx.Err(); err != nil {
			return contract.Graph{}, topology{}, err
		}
		edge := &g.Edges[i]
		source, sourceOK := index[edge.Source]
		target, targetOK := index[edge.Target]
		if !sourceOK || !targetOK || edge.ID != string(edge.Source)+"->"+string(edge.Target) {
			return bad("invalid graph edge")
		}
		if i > 0 && g.Edges[i-1].ID == edge.ID {
			return bad("duplicate graph edge")
		}
		edge.RelationIDs = sortedIDs(edge.RelationIDs)
		t.source[i], t.target[i] = source, target
		t.out[source] = append(t.out[source], i)
		t.in[target] = append(t.in[target], i)
	}
	return g, t, nil
}

func sortedStrings(values []string) []string {
	copy := append([]string{}, values...)
	slices.Sort(copy)
	return slices.Compact(copy)
}
