# Frozen foundation contract: ldm.v1

The authoritative Go types/interfaces are in `internal/contract`. JSON field
names below match their tags. Fixture format is independently versioned
`ldm.fixture.v1`. All shared changes need coordination across lanes; incompatible
changes require a version bump and fixture migration. Do not silently extend
inputs or reinterpret a v1 field while another lane builds against it.

## Common values and selection

IDs are stable opaque strings, separate from mutable issue `identifier` labels.
v1 IDs are 1–128 ASCII letters/digits/underscore/hyphen (Linear UUIDs fit).
Timestamps are RFC3339 UTC. Collections are always `[]`/`{}`, never `null`.
Nullable fields are explicitly represented as `null`; no omission is meaningful.
All browser data is credential-free; titles, names, URLs and status labels are
untrusted display data. Render text safely; only offer validated HTTPS Linear
links in later UI work.

| Type | Fields |
| --- | --- |
| Identity | `user {id,name}`, `workspace {id,name}`; no key or email |
| Team | `id,key,name` |
| Project | `id,name,teamIds[],status? {id,name,type,color,position}`; projects may span teams |
| Milestone | `id,name,projectId,sortOrder`; ascending Linear milestone order |
| Selection | `teamId,projectId,milestones {mode,ids[],includeNoMilestone}` |
| Issue | `id,identifier,title,url,teamId,projectId?,milestoneId?,state,assignee?,archived,updatedAt` |
| Workflow state | `id,name,type,color`; preserve raw upstream strings |
| Assignee | `{id,name}` or `null` |

Primary = non-archived issue in the selected team **AND** project **AND** milestone
scope. Completed, cancelled and isolated issues stay in scope. Selection modes:

```json
{"teamId":"team-a","projectId":"project-a","milestones":{"mode":"all","ids":[],"includeNoMilestone":true}}
```

`all` requires empty `ids` and `includeNoMilestone:true`. `explicit` ORs its IDs,
and optionally adds unassigned issues. Explicit empty IDs with true means **No
milestone**. Empty IDs with false is invalid. Canonicalization sorts/deduplicates
IDs without mutating the caller; a cache key includes this full selection plus
workspace/user identity. A2 validates membership using loaded selector metadata.
Up to 500 milestone IDs are accepted; IDs are never treated as display names.

## Loader evidence and graph boundary

`GraphInput` carries `meta,identity,selection,issues[],relations[],unavailable[],review`.
The loader supplies selected issues and accessible direct endpoints; the builder
still applies primary scope. Input fixtures may contain extra candidates to test
scope enforcement. A2 exhausts issues and each primary issue's outgoing/incoming
relation connections. It may hydrate neighbours but must not expand their own
relations recursively. Archived neighbours can be labelled context.

`Relation {id,type,issueId,relatedIssueId,observedVia}` uses
`observedVia:"relations"|"inverseRelations"` as provenance only. For `type:"blocks"`,
**issueId → relatedIssueId**, irrespective of observation direction. Only `blocks`
creates an edge; duplicate/related/similar/unknown kinds and parent hierarchy do
not. Preserve repeated observations in input. Deduplicate output by ordered
endpoint pair, accumulating distinct sorted relation IDs. Conflicting observations
of a relation ID are missing/uncertain evidence, not a reason to reverse edges.

`UnavailableEndpoint {id,reason}` uses `reason:"unreadable"|"missing"`. Prefer the
known stable endpoint UUID. If only a relation and endpoint role are known, use
`unavailable-<relationUUID>-source` or `...-target` consistently in the relation
and placeholder. Never invent an inaccessible title or identifier. Undisclosed
relations cannot be inferred; completeness is relative to API visibility.

`Graph {meta,selection,nodes[],edges[]}` is the builder's output. Include an edge
only if at least one endpoint is primary; direct incoming and outgoing endpoints
become context or unavailable nodes. An unrelated issue or second-hop neighbour
does not appear. Nodes and edges are sorted by ID.

| Output | Fields and semantics |
| --- | --- |
| Node | `id,scope,issue?,unavailableReason?,contextReasons[],readiness,displayStatus` |
| Scope | `primary`, `context`, `unavailable`; placeholder has null issue |
| Context reasons | Sorted subset of `team,project,milestone,archived`; empty for primary/unavailable |
| Edge | `id,source,target,relationIds[]`; stable ID is `source + "->" + target` |
| Counts | `primary,context,unavailable`; each category counted independently |

Builder leaves readiness `unknown` for primary nodes and `not_applicable` for
context/unavailable, with empty evidence lists. Analyzer fills primary readiness
and all display statuses. `GraphInput.review` passes unchanged to Analyzer; it is
not needed for graph structure. Builder/analyzer receive copies they own and may
not mutate shared loader/cache objects. Every service honors context cancellation.

## Readiness and presentation

`Readiness {status,blockerIds[],attentionIds[],reasons[]}` describes direct incoming
evidence. Lists are distinct/sorted. Completed prerequisites clear an edge;
known nonterminal prerequisites block; cancelled, unknown-type and unavailable
prerequisites require attention. Context issues can supply prerequisite state,
but context/unavailable nodes themselves always have `not_applicable` readiness.

For primary nodes, precedence is:

1. Completed/cancelled own state: `not_applicable`.
2. Any attention prerequisite: `attention` (keep known blocker IDs too).
3. Any known nonterminal prerequisite: `blocked`.
4. Incomplete metadata or unknown own workflow type: `unknown`.
5. Otherwise `clear` (dependency-clear, not a scheduling promise).

Known nonterminal types are `triage,backlog,unstarted,started`. Linear's raw
cancelled type is spelled `canceled`. Unknown types are preserved. Reason codes:
`incomplete_data,unknown_state,canceled_blocker,unknown_blocker,unavailable_blocker`.
Add `incomplete_data` to nonterminal primary readiness whenever any completeness
axis is false, even when known blockers already establish blocked/attention.

`displayStatus` values: `done,canceled,review,in_progress,startable,blocked,attention,unknown`.
Terminal state wins; unknown own state stays unknown. A recognized started state
keeps review/in-progress colour even with blockers. For other primary states,
use readiness (`clear` → `startable`). Nonterminal unstarted context is unknown,
never startable; recognized context started/terminal states retain their colours.

`ReviewConfig {stateIdsByTeam:{"teamID":["stateID"]}}` maps exact IDs per team.
A missing team entry falls back to exact case-sensitive name `In Review` on a
started state; an explicit empty list disables that fallback. Mapping is display
only and never changes readiness, completion, graph edges or chain membership.

## Cycles and longest dependency chain

`MapSnapshot` flattens Graph fields and adds `cycles[],longestChain,counts`.
Cycles are strongly connected components of the **primary induced graph**, including
terminal nodes: components of size >1 or a self-loop. `Cycle {nodeIds[],edgeIds[]}`
lists all internal edges, with sorted lists and components sorted by smallest ID.
Context nodes are excluded from cycle/chain analysis because they are not expanded.
Do not reverse edges for layout.

Longest chain uses the primary unfinished induced graph: exclude completed,
cancelled, context and unavailable nodes. Unknown workflow types remain unfinished.
All eligible issues have weight 1, so isolated unfinished nodes have depth 1.
`LongestChain {status,reason,length,nodeIds[],edgeIds[]}` returns the sorted union of
nodes and edges on **all** maximum-length paths, not an exponential path list.
Diamond ties include both branches; shorter branches do not get highlighted.

If any completeness axis is false: `disabled`, reason `incomplete`. Otherwise if
any primary cycle exists: `disabled`, reason `cyclic`. Disabled outputs have zero
length and empty lists. No eligible nodes: `empty`, length 0, empty reason/lists.
Otherwise: `available`, empty reason, length measured in nodes. This is structural
depth, not a duration-based critical path. Stale but formerly complete snapshots
keep their old analysis with a visible stale marker.

## Metadata and partial success

`Metadata {contractVersion,source,fetchedAt,lastSuccessfulAt?,stale,completeness,warnings[]}`
uses source `fixture|linear`. `fetchedAt` is the represented data's fetch time;
`lastSuccessfulAt` is the last complete successful fetch (null if none). A failed
refresh keeps the old data/timestamps, sets stale, and adds `refresh_failed`.
Initial partial data has a fetch timestamp and may have null lastSuccessfulAt.
Fixture times are fixed and do not advance on refresh.

`Completeness {issues,relations,endpoints}` means, respectively, all primary issue
pages exhausted, all primary incoming/outgoing relation pages exhausted, and all
known direct endpoints resolved. Every flag must be true to claim complete.
Partial failures use stable warnings `{code,message,issueIds[]}` with safe messages,
never raw API errors, query text, authentication headers or credentials.
Fixture warning codes include `issues_incomplete,relations_incomplete,unavailable_endpoint,refresh_failed`.
New warning codes are displayable as text; the booleans remain authoritative.

Loader returns useful partial GraphInput with nil error and explicit metadata.
MapService can likewise return a stale/partial snapshot with nil error. Non-nil
errors mean no usable response; the HTTP layer emits a generic redacted error.

## Services and HTTP

`Selectors` has Identity, Teams, Projects(teamID), Milestones(projectID).
`Loader` embeds it and adds Load(selection) → GraphInput.
`Builder.Build(input)` → Graph. `Analyzer.Analyze(graph,review)` → MapSnapshot.
`MapService.Map({selection,refresh})` → MapSnapshot. A2 owns orchestration, cache
and refresh; I1 wires the production services. F0 injects a recorded fixture service.
All methods receive context and return `(value,error)`.

| Endpoint | Request → response |
| --- | --- |
| `GET /api/v1/identity` | `{meta,data:Identity}` |
| `GET /api/v1/teams` | `{meta,data:Team[]}` |
| `GET /api/v1/projects?teamId=...` | `{meta,data:Project[]}` |
| `GET /api/v1/milestones?projectId=...` | `{meta,data:Milestone[]}` |
| `POST /api/v1/map` | `{selection,refresh:false}` → MapSnapshot |
| `GET /api/v1/preferences` | Preferences |
| `PUT /api/v1/preferences` | Preferences → validated/canonical Preferences |

Read-only map POST is an on-demand computation, never a Linear mutation. A2 must
return the effective selection; C1 ignores late results for previous selections.
Selectors return fully paginated arrays, with no GraphQL cursor in the browser API.
Empty arrays are success. JSON inputs reject unknown fields and trailing values,
are limited to 64 KiB, and require application/json. Invalid selection/JSON is 400;
wrong media type 415; fixture selection without a recorded case 422; service failure
503. Errors are `{contractVersion:"ldm.v1",error:{code,message}}` and never contain
upstream error details. Unknown API paths/methods currently return 404.

Requests must target numeric `127.0.0.1`; present Origin must exactly match the
local HTTP host/port. Cross-site Fetch Metadata is rejected. No CORS permission is
granted. Use same-origin fetch. These checks also protect the preferences write.

Preferences: `{contractVersion:"ldm.v1",selection:null|Selection,review:ReviewConfig}`.
There are no generic settings, URLs, file paths or credential fields. PUT replaces
the whole object; load first to preserve other non-secret settings. Selection IDs
need structural validation on save and membership revalidation on next live load.
`PreferenceStore.Load/Save` is injected into `server.Options`; C1 can remember
selection using this route without editing server internals. F0's memory store is
isolated from disk; Lane 1 later persists the same allowlist in `~/.ldm/config.json`
atomically with owner-only permissions, separate from encrypted credentials.

The optional development-only `GET /api/v1/demo` returns
`{name,description,cases:[{name,selection,positions:{nodeID:{x,y}}}]}`. It is absent
in live assembly. Positions are fixture presentation hints, never part of graph
analysis or the product API. C1/C2 consume `MapSnapshot` for production work.
