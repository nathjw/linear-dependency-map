package contract

import (
	"context"
	"errors"
	"regexp"
	"slices"
)

var ErrFixtureSelection = errors.New("selection has no recorded fixture output")

type Selectors interface {
	Identity(context.Context) (Response[Identity], error)
	Teams(context.Context) (Response[[]Team], error)
	Projects(context.Context, ID) (Response[[]Project], error)
	Milestones(context.Context, ID) (Response[[]Milestone], error)
}
type Loader interface {
	Selectors
	Load(context.Context, Selection) (GraphInput, error)
}
type Builder interface {
	Build(context.Context, GraphInput) (Graph, error)
}
type Analyzer interface {
	Analyze(context.Context, Graph, ReviewConfig) (MapSnapshot, error)
}
type MapService interface {
	Map(context.Context, MapRequest) (MapSnapshot, error)
}

// PreferenceStore stores non-secret settings only. A1/A2 can supply a file-backed
// adapter without changing the HTTP contract; fixture mode uses memory only.
type PreferenceStore interface {
	Load(context.Context) (Preferences, error)
	Save(context.Context, Preferences) error
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func ValidID(id ID) bool { return idPattern.MatchString(string(id)) }

// CanonicalSelection validates and sorts a copy. All includes no-milestone;
// explicit empty+includeNoMilestone is the separate No milestone selection.
func CanonicalSelection(s Selection) (Selection, error) {
	bad := errors.New("invalid selection")
	if !ValidID(s.TeamID) || !ValidID(s.ProjectID) || s.Milestones.IDs == nil || len(s.Milestones.IDs) > 500 {
		return Selection{}, bad
	}
	s.Milestones.IDs = slices.Clone(s.Milestones.IDs)
	for _, id := range s.Milestones.IDs {
		if !ValidID(id) {
			return Selection{}, bad
		}
	}
	slices.Sort(s.Milestones.IDs)
	s.Milestones.IDs = slices.Compact(s.Milestones.IDs)
	switch s.Milestones.Mode {
	case MilestonesAll:
		if len(s.Milestones.IDs) != 0 || !s.Milestones.IncludeNoMilestone {
			return Selection{}, bad
		}
	case MilestonesExplicit:
		if len(s.Milestones.IDs) == 0 && !s.Milestones.IncludeNoMilestone {
			return Selection{}, bad
		}
	default:
		return Selection{}, bad
	}
	return s, nil
}
func ValidatePreferences(p Preferences) error {
	if p.ContractVersion != Version || p.Review.StateIDsByTeam == nil || len(p.Review.StateIDsByTeam) > 500 {
		return errors.New("invalid preferences")
	}
	if p.Selection != nil {
		if _, err := CanonicalSelection(*p.Selection); err != nil {
			return err
		}
	}
	for team, states := range p.Review.StateIDsByTeam {
		if !ValidID(team) || states == nil || len(states) > 500 {
			return errors.New("invalid review mapping")
		}
		for _, state := range states {
			if !ValidID(state) {
				return errors.New("invalid review state")
			}
		}
	}
	return nil
}
