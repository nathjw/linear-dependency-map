package contract

import (
	"slices"
	"testing"
)

func TestSelectionModes(t *testing.T) {
	for _, tt := range []struct {
		name  string
		m     MilestoneSelection
		valid bool
	}{
		{"all", MilestoneSelection{MilestonesAll, []ID{}, true}, true},
		{"all-excludes-none", MilestoneSelection{MilestonesAll, []ID{}, false}, false},
		{"all-with-ids", MilestoneSelection{MilestonesAll, []ID{"m1"}, true}, false},
		{"no-milestone", MilestoneSelection{MilestonesExplicit, []ID{}, true}, true},
		{"empty-explicit", MilestoneSelection{MilestonesExplicit, []ID{}, false}, false},
		{"or", MilestoneSelection{MilestonesExplicit, []ID{"m2", "m1", "m2"}, false}, true},
		{"null-ids", MilestoneSelection{MilestonesAll, nil, true}, false},
		{"unknown-mode", MilestoneSelection{"future", []ID{}, true}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Selection{TeamID: "team-a", ProjectID: "project-a", Milestones: tt.m}
			before := slices.Clone(s.Milestones.IDs)
			got, err := CanonicalSelection(s)
			if (err == nil) != tt.valid {
				t.Fatalf("valid=%v error=%v", tt.valid, err)
			}
			if !slices.Equal(before, s.Milestones.IDs) {
				t.Fatal("mutated caller's IDs")
			}
			if tt.name == "or" && !slices.Equal(got.Milestones.IDs, []ID{"m1", "m2"}) {
				t.Fatal(got)
			}
		})
	}
}
