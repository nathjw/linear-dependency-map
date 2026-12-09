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

func longestChain(ctx context.Context, g contract.Graph, t topology, cyclic bool) (contract.LongestChain, error) {
	chain := contract.LongestChain{Status: contract.ChainDisabled, NodeIDs: []contract.ID{}, EdgeIDs: []string{}}
	if !g.Meta.Completeness.Complete() {
		chain.Reason = "incomplete"
		return chain, nil
	}
	if cyclic {
		chain.Reason = "cyclic"
		return chain, nil
	}
	eligible := make([]bool, len(g.Nodes))
	prefix, suffix, indegree := make([]int, len(g.Nodes)), make([]int, len(g.Nodes)), make([]int, len(g.Nodes))
	for i, node := range g.Nodes {
		eligible[i] = node.Scope == contract.ScopePrimary && !terminal(node.Issue.State.Type)
		if eligible[i] {
			prefix[i], suffix[i] = 1, 1
		}
	}
	for i := range g.Edges {
		if eligible[t.source[i]] && eligible[t.target[i]] {
			indegree[t.target[i]]++
		}
	}
	order := make([]int, 0, len(g.Nodes))
	for i := range g.Nodes {
		if eligible[i] && indegree[i] == 0 {
			order = append(order, i)
		}
	}
	// The queue doubles as topological order. Traverse only original edges
	// whose endpoints are both eligible: never bridge excluded terminal nodes.
	for head := 0; head < len(order); head++ {
		if err := ctx.Err(); err != nil {
			return contract.LongestChain{}, err
		}
		n := order[head]
		chain.Length = max(chain.Length, prefix[n])
		for _, edge := range t.out[n] {
			next := t.target[edge]
			if eligible[next] {
				prefix[next] = max(prefix[next], prefix[n]+1)
				indegree[next]--
				if indegree[next] == 0 {
					order = append(order, next)
				}
			}
		}
	}
	if len(order) == 0 {
		chain.Status = contract.ChainEmpty
		return chain, nil
	}
	for i := len(order) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return contract.LongestChain{}, err
		}
		n := order[i]
		for _, edge := range t.out[n] {
			if next := t.target[edge]; eligible[next] {
				suffix[n] = max(suffix[n], suffix[next]+1)
			}
		}
	}
	// Membership in any maximum path needs only longest prefix/suffix lengths.
	// Paths can be exponentially numerous; these two passes remain O(V+E).
	chain.Status = contract.ChainAvailable
	for i, node := range g.Nodes {
		if eligible[i] && prefix[i]+suffix[i]-1 == chain.Length {
			chain.NodeIDs = append(chain.NodeIDs, node.ID)
		}
	}
	for i, edge := range g.Edges {
		if eligible[t.source[i]] && eligible[t.target[i]] && prefix[t.source[i]]+suffix[t.target[i]] == chain.Length {
			chain.EdgeIDs = append(chain.EdgeIDs, edge.ID)
		}
	}
	return chain, nil
}
