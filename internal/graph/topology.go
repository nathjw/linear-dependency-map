package graph

import (
	"cmp"
	"context"
	"slices"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

// Iterative Kosaraju traversal finds primary SCCs in O(V+E), including terminal
// nodes. Context adjacency is not expanded and cannot establish a primary cycle.
func primaryCycles(ctx context.Context, g contract.Graph, t topology) ([]contract.Cycle, error) {
	type frame struct{ node, next int }
	seen := make([]bool, len(g.Nodes))
	order := make([]int, 0, len(g.Nodes))
	stack := []frame{}
	for root, node := range g.Nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if node.Scope != contract.ScopePrimary || seen[root] {
			continue
		}
		seen[root] = true
		stack = append(stack, frame{node: root})
		for len(stack) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			f := &stack[len(stack)-1]
			if f.next == len(t.out[f.node]) {
				order = append(order, f.node)
				stack = stack[:len(stack)-1]
				continue
			}
			next := t.target[t.out[f.node][f.next]]
			f.next++
			if g.Nodes[next].Scope == contract.ScopePrimary && !seen[next] {
				seen[next] = true
				stack = append(stack, frame{node: next})
			}
		}
	}
	component := make([]int, len(g.Nodes))
	for i := range component {
		component[i] = -1
	}
	components := []contract.Cycle{}
	pending := []int{}
	for i := len(order) - 1; i >= 0; i-- {
		root := order[i]
		if component[root] >= 0 {
			continue
		}
		id := len(components)
		part := contract.Cycle{NodeIDs: []contract.ID{}, EdgeIDs: []string{}}
		component[root] = id
		pending = append(pending, root)
		for len(pending) > 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			n := pending[len(pending)-1]
			pending = pending[:len(pending)-1]
			part.NodeIDs = append(part.NodeIDs, g.Nodes[n].ID)
			for _, edge := range t.in[n] {
				next := t.source[edge]
				if g.Nodes[next].Scope == contract.ScopePrimary && component[next] < 0 {
					component[next] = id
					pending = append(pending, next)
				}
			}
		}
		slices.Sort(part.NodeIDs)
		components = append(components, part)
	}
	// Scan edges once, not once per component. All internal SCC edges explain
	// the cycle, including chords; edges entering/leaving a cycle do not.
	for i, edge := range g.Edges {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id := component[t.source[i]]
		if id >= 0 && id == component[t.target[i]] {
			components[id].EdgeIDs = append(components[id].EdgeIDs, edge.ID)
		}
	}
	cycles := []contract.Cycle{}
	for _, part := range components {
		if len(part.NodeIDs) > 1 || len(part.EdgeIDs) > 0 {
			cycles = append(cycles, part)
		}
	}
	slices.SortFunc(cycles, func(a, b contract.Cycle) int { return cmp.Compare(a.NodeIDs[0], b.NodeIDs[0]) })
	return cycles, nil
}
