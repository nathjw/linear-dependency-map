package graph

import "github.com/nathjw/linear-dependency-map/internal/contract"

func terminal(state contract.WorkflowType) bool {
	return state == contract.StateCompleted || state == contract.StateCanceled
}

func knownUnfinished(state contract.WorkflowType) bool {
	switch state {
	case contract.StateTriage, contract.StateBacklog, contract.StateUnstarted, contract.StateStarted:
		return true
	}
	return false
}

func deriveReadiness(node contract.Node, nodes []contract.Node, incoming, sources []int, complete bool) contract.Readiness {
	r := contract.Readiness{Status: contract.ReadinessNotApplicable, BlockerIDs: []contract.ID{}, AttentionIDs: []contract.ID{}, Reasons: []string{}}
	if node.Scope != contract.ScopePrimary || terminal(node.Issue.State.Type) {
		return r
	}
	if !complete {
		r.Reasons = append(r.Reasons, "incomplete_data")
	}
	if !knownUnfinished(node.Issue.State.Type) {
		r.Reasons = append(r.Reasons, "unknown_state")
	}
	for _, edge := range incoming {
		prerequisite := nodes[sources[edge]]
		switch {
		case prerequisite.Issue == nil:
			r.AttentionIDs = append(r.AttentionIDs, prerequisite.ID)
			r.Reasons = append(r.Reasons, "unavailable_blocker")
		case prerequisite.Issue.State.Type == contract.StateCompleted:
			// Completion clears this edge, independently of presentation mapping.
		case prerequisite.Issue.State.Type == contract.StateCanceled:
			r.AttentionIDs = append(r.AttentionIDs, prerequisite.ID)
			r.Reasons = append(r.Reasons, "canceled_blocker")
		case knownUnfinished(prerequisite.Issue.State.Type):
			r.BlockerIDs = append(r.BlockerIDs, prerequisite.ID)
		default:
			r.AttentionIDs = append(r.AttentionIDs, prerequisite.ID)
			r.Reasons = append(r.Reasons, "unknown_blocker")
		}
	}
	// Attention > known blocking > uncertainty > clear. Keep every evidence
	// list, so the headline never hides a second signal from the detail panel.
	switch {
	case len(r.AttentionIDs) > 0:
		r.Status = contract.ReadinessAttention
	case len(r.BlockerIDs) > 0:
		r.Status = contract.ReadinessBlocked
	case len(r.Reasons) > 0:
		r.Status = contract.ReadinessUnknown
	default:
		r.Status = contract.ReadinessClear
	}
	r.BlockerIDs = sortedIDs(r.BlockerIDs)
	r.AttentionIDs = sortedIDs(r.AttentionIDs)
	r.Reasons = sortedStrings(r.Reasons)
	return r
}

type reviewStates map[contract.ID]map[contract.ID]bool

func reviewMapping(config contract.ReviewConfig) reviewStates {
	mapping := make(reviewStates, len(config.StateIDsByTeam))
	for team, ids := range config.StateIDsByTeam {
		mapping[team] = make(map[contract.ID]bool, len(ids))
		for _, id := range ids {
			mapping[team][id] = true
		}
	}
	return mapping
}

func displayStatus(node contract.Node, review reviewStates) contract.DisplayStatus {
	if node.Issue == nil {
		return contract.DisplayUnknown
	}
	state := node.Issue.State
	switch state.Type {
	case contract.StateCompleted:
		return contract.DisplayDone
	case contract.StateCanceled:
		return contract.DisplayCanceled
	case contract.StateStarted:
		ids, configured := review[node.Issue.TeamID]
		if ids[state.ID] || (!configured && state.Name == "In Review") {
			return contract.DisplayReview
		}
		return contract.DisplayProgress
	}
	if !knownUnfinished(state.Type) || node.Scope != contract.ScopePrimary {
		return contract.DisplayUnknown
	}
	switch node.Readiness.Status {
	case contract.ReadinessClear:
		return contract.DisplayStartable
	case contract.ReadinessBlocked:
		return contract.DisplayBlocked
	case contract.ReadinessAttention:
		return contract.DisplayAttention
	default:
		return contract.DisplayUnknown
	}
}
