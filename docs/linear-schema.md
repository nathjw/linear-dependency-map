# Public Linear validation (9 December 2026, Australia/Brisbane)

Checked the public [Linear SDK schema](https://github.com/linear/linear/blob/63a5eabc37c5798436cbd002e93a989bbd3a6c2b/packages/sdk/src/schema.graphql)
at commit `63a5eabc37c5798436cbd002e93a989bbd3a6c2b`, plus the public developer docs.
No authenticated requests were made. Schema correspondence:

| Application | GraphQL fields |
| --- | --- |
| Identity | `viewer { id name }`, `organization { id name }` |
| Selectors | `teams`, `Team.projects`, `Project.teams`, `Project.projectMilestones`; `ProjectMilestone.project` |
| Issue | `id identifier title url team project projectMilestone state assignee archivedAt updatedAt` |
| State | `WorkflowState.id name type color`; type is a string, not an enum |
| Relations | `Issue.relations`, `Issue.inverseRelations`; `IssueRelation.id type issue relatedIssue` |
| Filters | `IssueFilter.team`, `.project`, `.projectMilestone`, `.or`; nullable milestone filter |

For `blocks`, `issue` is the blocker and `relatedIssue` the blocked target. Reading
inverseRelations does not invert that pair. `projectMilestone`, not `milestone`,
is the upstream field. `archivedAt:null` means active. Default list exclusion of
archived resources must not exclude an explicitly hydrated context endpoint.

[Pagination](https://linear.app/developers/pagination): use `first/after` and read
`nodes` plus `pageInfo {hasNextPage,endCursor}` until exhausted. The default first
page is only 50. Paginate every connection independently, including project teams,
milestones, primary issues and both relation connections for each primary issue.
An outer page's completion says nothing about nested pages. A2 must treat missing
or repeated cursors, interrupted pagination, and GraphQL partial errors as incomplete.

[Authentication and errors](https://linear.app/developers/graphql): personal keys
use the Authorization header directly (no browser exposure). HTTP success can
still contain GraphQL errors. Use read-only query operations only. A2 should handle
[rate limits](https://linear.app/developers/rate-limiting) with bounded retries and
cancellation; do not assume full data after a partial response.

Authenticated smoke test still required in A2/I1: validate the current workspace
schema/query permissions, identity, a multi-page team/project selection including
unassigned milestones, and a known blocker pair seen from both relation views.
Confirm a cross-team/project boundary and an inaccessible endpoint if reproducible.
Verify actual workflow type/name/ID values and archived endpoint visibility. Public
schema validation cannot prove visibility behavior or the user's permissions.
No real API key blocks F0 or the independent fixture lanes.
