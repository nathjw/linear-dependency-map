package fixtures

import (
	"fmt"
	"slices"
	"time"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

// Large generates the versioned, seed-free 500-node/2,000-edge performance input
// and a closed-form oracle. It is a construction, not a general graph analyzer.
// There are 25 layers of 20 nodes. Four cyclic offsets connect adjacent layers;
// the first four boundaries have a fifth offset: 24*20*4 + 4*20 = 2,000 edges.
func Large() Fixture {
	f, err := Read("empty")
	if err != nil {
		panic(err)
	} // an embedded build-time fixture must be valid
	f.Name = "large"
	f.Description = "Deterministic 500-node / 2,000-edge demonstration; performance is a target, not a measured claim."
	c := &f.Cases[0]
	c.Positions = make(map[contract.ID]Position)
	id := func(n int) contract.ID { return contract.ID(fmt.Sprintf("perf-%03d", n)) }
	updated := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	project, milestone := contract.ID("project-a"), contract.ID("m1")
	for n := 0; n < 500; n++ {
		i := contract.Issue{ID: id(n), Identifier: fmt.Sprintf("PERF-%d", n+1), Title: fmt.Sprintf("Demonstration layer %d / issue %d", n/20+1, n%20+1), URL: fmt.Sprintf("https://linear.app/demo/issue/PERF-%d", n+1), TeamID: "team-a", ProjectID: &project, MilestoneID: &milestone, State: contract.WorkflowState{ID: "state-unstarted", Name: "Todo", Type: contract.StateUnstarted, Color: "#888888"}, UpdatedAt: updated}
		c.Input.Issues = append(c.Input.Issues, i)
		r := contract.Readiness{Status: contract.ReadinessClear, BlockerIDs: []contract.ID{}, AttentionIDs: []contract.ID{}, Reasons: []string{}}
		display := contract.DisplayStartable
		if n >= 20 {
			r.Status = contract.ReadinessBlocked
			display = contract.DisplayBlocked
		}
		c.Expected.Nodes = append(c.Expected.Nodes, contract.Node{ID: i.ID, Scope: contract.ScopePrimary, Issue: &i, ContextReasons: []string{}, Readiness: r, DisplayStatus: display})
		c.Expected.LongestChain.NodeIDs = append(c.Expected.LongestChain.NodeIDs, i.ID)
		c.Positions[i.ID] = Position{X: 30 + (n%20)*180, Y: 30 + (n/20)*120}
	}
	for layer := 0; layer < 24; layer++ {
		for col := 0; col < 20; col++ {
			offsets := 4
			if layer < 4 {
				offsets = 5
			}
			for offset := 0; offset < offsets; offset++ {
				a, b := layer*20+col, (layer+1)*20+(col+offset)%20
				rid := contract.ID(fmt.Sprintf("r-%03d-%03d", a, b))
				eid := string(id(a)) + "->" + string(id(b))
				c.Input.Relations = append(c.Input.Relations, contract.Relation{ID: rid, Type: contract.RelationBlocks, IssueID: id(a), RelatedIssueID: id(b), ObservedVia: contract.Relations})
				c.Expected.Edges = append(c.Expected.Edges, contract.Edge{ID: eid, Source: id(a), Target: id(b), RelationIDs: []contract.ID{rid}})
				c.Expected.Nodes[b].Readiness.BlockerIDs = append(c.Expected.Nodes[b].Readiness.BlockerIDs, id(a))
				c.Expected.LongestChain.EdgeIDs = append(c.Expected.LongestChain.EdgeIDs, eid)
			}
		}
	}
	slices.SortFunc(c.Expected.Edges, func(a, b contract.Edge) int {
		if a.ID < b.ID {
			return -1
		}
		if a.ID > b.ID {
			return 1
		}
		return 0
	})
	slices.Sort(c.Expected.LongestChain.EdgeIDs)
	for i := range c.Expected.Nodes {
		slices.Sort(c.Expected.Nodes[i].Readiness.BlockerIDs)
	}
	c.Expected.Counts.Primary = 500
	c.Expected.LongestChain.Status = contract.ChainAvailable
	c.Expected.LongestChain.Length = 25
	return f
}
