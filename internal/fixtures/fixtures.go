// Package fixtures supplies recorded ldm.fixture.v1 evidence, not graph logic.
package fixtures

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"slices"

	"github.com/nathjw/linear-dependency-map/internal/contract"
)

//go:embed data/*.json
var files embed.FS

type Catalog struct {
	Identity   contract.Identity    `json:"identity"`
	Teams      []contract.Team      `json:"teams"`
	Projects   []contract.Project   `json:"projects"`
	Milestones []contract.Milestone `json:"milestones"`
}
type Position struct {
	X int `json:"x"`
	Y int `json:"y"`
}
type Case struct {
	Name      string                   `json:"name"`
	Input     contract.GraphInput      `json:"input"`
	Expected  contract.MapSnapshot     `json:"expected"`
	Positions map[contract.ID]Position `json:"positions"`
}
type Fixture struct {
	FixtureVersion string  `json:"fixtureVersion"`
	Name           string  `json:"name"`
	Description    string  `json:"description"`
	Catalog        Catalog `json:"catalog"`
	Cases          []Case  `json:"cases"`
}

func Names() []string {
	entries, _ := files.ReadDir("data")
	names := make([]string, 0, len(entries)+1)
	for _, entry := range entries {
		name := entry.Name()
		names = append(names, name[:len(name)-5])
	}
	names = append(names, "large")
	slices.Sort(names)
	return names
}
func Read(name string) (Fixture, error) {
	if name == "large" {
		return Large(), nil
	}
	if !slices.Contains(Names(), name) {
		return Fixture{}, fmt.Errorf("unknown fixture %q", name)
	}
	f, err := files.Open("data/" + name + ".json")
	if err != nil {
		return Fixture{}, err
	}
	defer f.Close()
	return Decode(f)
}
func Decode(r io.Reader) (Fixture, error) {
	var f Fixture
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return f, err
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return f, fmt.Errorf("fixture has trailing data")
	}
	if f.FixtureVersion != contract.FixtureVersion || len(f.Cases) == 0 {
		return f, fmt.Errorf("unsupported fixture")
	}
	return f, nil
}

// Service returns a fresh copy of recorded outputs so request consumers cannot
// mutate later responses. It deliberately refuses selections without evidence.
type Service struct{ name string }

func NewService(name string) (*Service, error) {
	if _, err := Read(name); err != nil {
		return nil, err
	}
	return &Service{name: name}, nil
}
func (s *Service) fixture(ctx context.Context) (Fixture, error) {
	if err := ctx.Err(); err != nil {
		return Fixture{}, err
	}
	return Read(s.name)
}
func (s *Service) Identity(ctx context.Context) (contract.Response[contract.Identity], error) {
	f, err := s.fixture(ctx)
	if err != nil {
		return contract.Response[contract.Identity]{}, err
	}
	return contract.Response[contract.Identity]{Meta: f.Cases[0].Input.Meta, Data: f.Catalog.Identity}, nil
}
func (s *Service) Teams(ctx context.Context) (contract.Response[[]contract.Team], error) {
	f, err := s.fixture(ctx)
	if err != nil {
		return contract.Response[[]contract.Team]{}, err
	}
	return contract.Response[[]contract.Team]{Meta: f.Cases[0].Input.Meta, Data: f.Catalog.Teams}, nil
}
func (s *Service) Projects(ctx context.Context, team contract.ID) (contract.Response[[]contract.Project], error) {
	f, err := s.fixture(ctx)
	if err != nil {
		return contract.Response[[]contract.Project]{}, err
	}
	out := []contract.Project{}
	for _, p := range f.Catalog.Projects {
		if slices.Contains(p.TeamIDs, team) {
			out = append(out, p)
		}
	}
	return contract.Response[[]contract.Project]{Meta: f.Cases[0].Input.Meta, Data: out}, nil
}
func (s *Service) Milestones(ctx context.Context, project contract.ID) (contract.Response[[]contract.Milestone], error) {
	f, err := s.fixture(ctx)
	if err != nil {
		return contract.Response[[]contract.Milestone]{}, err
	}
	out := []contract.Milestone{}
	for _, m := range f.Catalog.Milestones {
		if m.ProjectID == project {
			out = append(out, m)
		}
	}
	return contract.Response[[]contract.Milestone]{Meta: f.Cases[0].Input.Meta, Data: out}, nil
}
func (s *Service) find(ctx context.Context, selection contract.Selection) (Case, error) {
	want, err := contract.CanonicalSelection(selection)
	if err != nil {
		return Case{}, err
	}
	f, err := s.fixture(ctx)
	if err != nil {
		return Case{}, err
	}
	for _, c := range f.Cases {
		got, err := contract.CanonicalSelection(c.Input.Selection)
		if err != nil {
			return Case{}, err
		}
		if got.TeamID == want.TeamID && got.ProjectID == want.ProjectID && got.Milestones.Mode == want.Milestones.Mode && got.Milestones.IncludeNoMilestone == want.Milestones.IncludeNoMilestone && slices.Equal(got.Milestones.IDs, want.Milestones.IDs) {
			return c, nil
		}
	}
	return Case{}, contract.ErrFixtureSelection
}
func (s *Service) Load(ctx context.Context, selection contract.Selection) (contract.GraphInput, error) {
	c, err := s.find(ctx, selection)
	return c.Input, err
}
func (s *Service) Map(ctx context.Context, r contract.MapRequest) (contract.MapSnapshot, error) {
	c, err := s.find(ctx, r.Selection)
	return c.Expected, err
}

var _ contract.Loader = (*Service)(nil)
var _ contract.MapService = (*Service)(nil)
