// Package contract defines the shared, credential-free ldm.v1 boundary.
// Changes require coordination between all three implementation lanes.
package contract

import "time"

const Version = "ldm.v1"
const FixtureVersion = "ldm.fixture.v1"

// ID is a stable opaque resource ID, never an issue's mutable display identifier.
type ID string

type Person struct {
	ID   ID     `json:"id"`
	Name string `json:"name"`
}
type Workspace struct {
	ID   ID     `json:"id"`
	Name string `json:"name"`
}
type Identity struct {
	User      Person    `json:"user"`
	Workspace Workspace `json:"workspace"`
}
type Team struct {
	ID   ID     `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
}
type Project struct {
	ID      ID             `json:"id"`
	Name    string         `json:"name"`
	TeamIDs []ID           `json:"teamIds"`
	Status  *ProjectStatus `json:"status,omitempty"`
}
type ProjectStatus struct {
	ID       ID      `json:"id"`
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Color    string  `json:"color"`
	Position float64 `json:"position"`
}
type Milestone struct {
	ID        ID      `json:"id"`
	Name      string  `json:"name"`
	ProjectID ID      `json:"projectId"`
	SortOrder float64 `json:"sortOrder"`
}
type MilestoneMode string

const (
	MilestonesAll      MilestoneMode = "all"
	MilestonesExplicit MilestoneMode = "explicit"
)

type MilestoneSelection struct {
	Mode               MilestoneMode `json:"mode"`
	IDs                []ID          `json:"ids"`
	IncludeNoMilestone bool          `json:"includeNoMilestone"`
}
type Selection struct {
	TeamID     ID                 `json:"teamId"`
	ProjectID  ID                 `json:"projectId"`
	Milestones MilestoneSelection `json:"milestones"`
}

// WorkflowType preserves new/unrecognized upstream values, never guesses them.
type WorkflowType string

const (
	StateTriage    WorkflowType = "triage"
	StateBacklog   WorkflowType = "backlog"
	StateUnstarted WorkflowType = "unstarted"
	StateStarted   WorkflowType = "started"
	StateCompleted WorkflowType = "completed"
	StateCanceled  WorkflowType = "canceled"
)

type WorkflowState struct {
	ID    ID           `json:"id"`
	Name  string       `json:"name"`
	Type  WorkflowType `json:"type"`
	Color string       `json:"color"`
}
type Issue struct {
	ID          ID            `json:"id"`
	Identifier  string        `json:"identifier"`
	Title       string        `json:"title"`
	URL         string        `json:"url"`
	TeamID      ID            `json:"teamId"`
	ProjectID   *ID           `json:"projectId"`
	MilestoneID *ID           `json:"milestoneId"`
	State       WorkflowState `json:"state"`
	Assignee    *Person       `json:"assignee"`
	Archived    bool          `json:"archived"`
	UpdatedAt   time.Time     `json:"updatedAt"`
}
type RelationType string

const RelationBlocks RelationType = "blocks"

type RelationView string

const (
	Relations        RelationView = "relations"
	InverseRelations RelationView = "inverseRelations"
)

// Relation is loader evidence. IssueID -> RelatedIssueID for type=blocks,
// regardless of ObservedVia. Other relation types never become blocking edges.
type Relation struct {
	ID             ID           `json:"id"`
	Type           RelationType `json:"type"`
	IssueID        ID           `json:"issueId"`
	RelatedIssueID ID           `json:"relatedIssueId"`
	ObservedVia    RelationView `json:"observedVia"`
}
type UnavailableReason string

const (
	Unreadable UnavailableReason = "unreadable"
	Missing    UnavailableReason = "missing"
)

type UnavailableEndpoint struct {
	ID     ID                `json:"id"`
	Reason UnavailableReason `json:"reason"`
}
type Source string

const (
	SourceFixture Source = "fixture"
	SourceLinear  Source = "linear"
)

type Completeness struct {
	Issues    bool `json:"issues"`
	Relations bool `json:"relations"`
	Endpoints bool `json:"endpoints"`
}

func (c Completeness) Complete() bool { return c.Issues && c.Relations && c.Endpoints }

type Warning struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	IssueIDs []ID   `json:"issueIds"`
}
type Metadata struct {
	ContractVersion  string       `json:"contractVersion"`
	Source           Source       `json:"source"`
	FetchedAt        time.Time    `json:"fetchedAt"`
	LastSuccessfulAt *time.Time   `json:"lastSuccessfulAt"`
	Stale            bool         `json:"stale"`
	Completeness     Completeness `json:"completeness"`
	Warnings         []Warning    `json:"warnings"`
}
type Response[T any] struct {
	Meta Metadata `json:"meta"`
	Data T        `json:"data"`
}

// Review mapping is presentation only; it never changes completion semantics.
// Missing team entry uses exact name "In Review"; present [] disables mapping.
type ReviewConfig struct {
	StateIDsByTeam map[ID][]ID `json:"stateIdsByTeam"`
}
type GraphInput struct {
	Meta        Metadata              `json:"meta"`
	Identity    Identity              `json:"identity"`
	Selection   Selection             `json:"selection"`
	Issues      []Issue               `json:"issues"`
	Relations   []Relation            `json:"relations"`
	Unavailable []UnavailableEndpoint `json:"unavailable"`
	Review      ReviewConfig          `json:"review"`
}
type NodeScope string

const (
	ScopePrimary     NodeScope = "primary"
	ScopeContext     NodeScope = "context"
	ScopeUnavailable NodeScope = "unavailable"
)

type ReadinessStatus string

const (
	ReadinessClear         ReadinessStatus = "clear"
	ReadinessBlocked       ReadinessStatus = "blocked"
	ReadinessAttention     ReadinessStatus = "attention"
	ReadinessUnknown       ReadinessStatus = "unknown"
	ReadinessNotApplicable ReadinessStatus = "not_applicable"
)

type Readiness struct {
	Status       ReadinessStatus `json:"status"`
	BlockerIDs   []ID            `json:"blockerIds"`
	AttentionIDs []ID            `json:"attentionIds"`
	Reasons      []string        `json:"reasons"`
}
type DisplayStatus string

const (
	DisplayDone      DisplayStatus = "done"
	DisplayCanceled  DisplayStatus = "canceled"
	DisplayReview    DisplayStatus = "review"
	DisplayProgress  DisplayStatus = "in_progress"
	DisplayStartable DisplayStatus = "startable"
	DisplayBlocked   DisplayStatus = "blocked"
	DisplayAttention DisplayStatus = "attention"
	DisplayUnknown   DisplayStatus = "unknown"
)

type Node struct {
	ID                ID                 `json:"id"`
	Scope             NodeScope          `json:"scope"`
	Issue             *Issue             `json:"issue"`
	UnavailableReason *UnavailableReason `json:"unavailableReason"`
	ContextReasons    []string           `json:"contextReasons"`
	Readiness         Readiness          `json:"readiness"`
	DisplayStatus     DisplayStatus      `json:"displayStatus"`
}
type Edge struct {
	ID          string `json:"id"`
	Source      ID     `json:"source"`
	Target      ID     `json:"target"`
	RelationIDs []ID   `json:"relationIds"`
}
type Graph struct {
	Meta      Metadata  `json:"meta"`
	Selection Selection `json:"selection"`
	Nodes     []Node    `json:"nodes"`
	Edges     []Edge    `json:"edges"`
}
type Cycle struct {
	NodeIDs []ID     `json:"nodeIds"`
	EdgeIDs []string `json:"edgeIds"`
}
type ChainStatus string

const (
	ChainAvailable ChainStatus = "available"
	ChainEmpty     ChainStatus = "empty"
	ChainDisabled  ChainStatus = "disabled"
)

// NodeIDs and EdgeIDs are the union of ALL maximum-length paths (no exponential
// enumeration). Length counts nodes; a single unfinished isolated issue is 1.
type LongestChain struct {
	Status  ChainStatus `json:"status"`
	Reason  string      `json:"reason"`
	Length  int         `json:"length"`
	NodeIDs []ID        `json:"nodeIds"`
	EdgeIDs []string    `json:"edgeIds"`
}
type Counts struct {
	Primary     int `json:"primary"`
	Context     int `json:"context"`
	Unavailable int `json:"unavailable"`
}
type MapSnapshot struct {
	Graph
	Cycles       []Cycle      `json:"cycles"`
	LongestChain LongestChain `json:"longestChain"`
	Counts       Counts       `json:"counts"`
}
type MapRequest struct {
	Selection Selection `json:"selection"`
	Refresh   bool      `json:"refresh"`
}

// Preferences is an allowlist: no free-form settings, credentials or file paths.
type Preferences struct {
	ContractVersion string       `json:"contractVersion"`
	Selection       *Selection   `json:"selection"`
	Review          ReviewConfig `json:"review"`
}
type APIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
type ErrorResponse struct {
	ContractVersion string   `json:"contractVersion"`
	Error           APIError `json:"error"`
}
