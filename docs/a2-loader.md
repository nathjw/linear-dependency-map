# A2 Linear loader and local API handoff

A2 consumes the integrated F0 `ldm.v1` / `ldm.fixture.v1` interfaces and A1
credential lifecycle (base `d996f657a202b3919d4f6d8825a49b595ff7a767`). It does not
change the shared JSON contract or assemble unfinished Lane 2/3 services.

## Assembly for I1

After A1 loads the saved key, construct `linear.NewClient(key,
linear.ClientOptions{})`. The client copies the credential for its process
lifetime; it has no environment, browser, or preference credential input.
Create `server.NewFilePreferences(filepath.Join(home, ".ldm"))` and
`server.NewMapService(client, builder, analyzer, preferences)`. Inject those into
`server.New` as `Selectors: client`, `Maps: maps`, `Preferences: preferences`, and
retain the existing embedded assets, literal IPv4 listener and startup lifecycle.
I1 replaces the A1-only `identityService` assembly in `cmd/ldm/main.go` with this
combination. A2 tests inject independent builder/analyzer fakes; no B2 code is
required. Key changes take effect only after restart, creating a new client/cache.

`FilePreferences` stores only the frozen allowlist, writes atomically with fsync,
uses 0700/0600 directory/file permissions, rejects symlinks and malformed or
unknown fields, and leaves credentials untouched. A missing file returns empty
preferences. Corrupt preferences produce a safe error without overwriting them.
Review mappings, including an explicit empty list that disables fallback, survive
restart. Remembered selections are structurally validated on restore and their
team/project/milestone membership is revalidated during live loading.

## Loading and failure behavior

Queries enumerate accessible teams, team-associated projects, every project's
team memberships, project milestones, scoped issues, both relation views per
primary issue, and direct blocking endpoint metadata. Status IDs, names, types
and colours are carried from each issue's `state`; there is no additional status
HTTP route in v1. All includes unassigned milestones; explicit milestones use
an OR filter, optionally including `projectMilestone: {null: true}`. Team and
project are AND constraints. Completed, canceled and isolated issues remain;
primary issue queries exclude archived issues. Direct endpoint queries may load
archived context. Related/duplicate links remain evidence only and do not cause
context expansion or become blocking edges.

Every connection uses explicit `first: 50` and independent cursors, including
project teams and each incoming/outgoing relation connection. Requests have a
15-second ceiling; a paginated operation has a 2-minute deadline. Four workers
and a client-wide semaphore bound concurrency. Responses are limited to 4 MiB,
requests to 128 KiB, and connections to 1,000 pages. Missing or repeated cursors,
missing fields, a reached limit, GraphQL errors, or unavailable endpoints prevent
a complete claim. These safeguards do not silently truncate a successful graph.

Rate limits (HTTP 429 or GraphQL RATELIMITED), 502/503/504 retry at most twice.
Retry-After seconds/dates and Linear reset timestamps are respected. A hint over
five seconds ends the attempt instead of retrying early. Waiting is cancellable.
Authentication/permission failures are not retried. No upstream error text,
request bodies, headers or credentials enter diagnostics or browser error bodies.
Personal API keys use the raw Authorization value; redirects are refused.

Cache keys include workspace, user and the full canonical selection. Up to 32
complete graphs are retained in memory with least-recently-used eviction; current
review mappings are reapplied on reads. Initial partial data is returned with
warnings and is never cached as a success. Failed/partial refreshes return the
prior complete graph marked stale, preserving fetchedAt and lastSuccessfulAt.
The last verified identity is bound to the fixed loader/immutable credential
for the service lifetime. Transient identity transport, rate-limit, timeout and
server failures return matching cached selections as stale, for both refresh
and ordinary reads, with their original timestamps. Uncached selections still
fail. Credential rejection, incomplete identity and account mismatches revoke
that fallback until identity is verified again. A verified account change uses
only the new account's cache key; a new service starts without a retained identity.

Each map request has an internal generation and cancellation context. A later map
request cancels the previous request; its old result cannot publish into cache,
even if an adapter ignores cancellation. v1 returns the effective selection; the
browser must continue using its own request generation to reject late HTTP
responses, including repeated requests for the same selection. The service has
one active map request across tabs. No request-ID JSON extension was introduced.

## Evidence and remaining live check

The current [public Linear schema](https://raw.githubusercontent.com/linear/linear/master/packages/sdk/src/schema.graphql)
was checked on 9 December 2026 (Australia/Brisbane): `IssueRelation.issue` is the
source and `relatedIssue` the target; for `blocks`, source blocks target. Reading
`inverseRelations` does not reverse these fields. The HTTP fixture checks a→b
seen from a's outgoing page and b's inverse page, preserving duplicate evidence.
The schema also supports `projectMilestone`, nullable milestone filters and the
selector connections used here. [Authentication and partial GraphQL errors](https://linear.app/developers/graphql)
and [retry headers](https://linear.app/developers/rate-limiting) were checked
against the current developer documentation. These are schema/fixture checks,
not authenticated observations.

No `~/.ldm/credentials.enc` exists in the execution environment, so no live query
or desktop-keyring credential load was attempted. I1 must perform this check in
the user's desktop session after `ldm auth set`, using the saved encrypted key:

1. Verify identity and choose a known accessible team/project with a known blocker
   pair. Check shared-project team memberships and all milestone options.
2. Load All, one/multiple milestones, and No milestone. Compare Linear's primary
   issues, including completed/canceled/isolated and unassigned issues; verify
   archived primary issues are excluded.
3. Confirm a known source blocker → target pair from both relation views, a direct
   cross-team/project neighbour, and actual workflow ID/name/type values. Verify
   an archived neighbour and unreadable endpoint if reproducible.
4. Exercise selections with more than 50 issues and a relation connection with
   more than 50 entries where available. Record if live pagination data is not
   available; HTTP fixtures cover these paths independently.
5. Refresh, interrupt connectivity, and confirm stale data retains its original
   time. Rapidly change selections and ensure no late result replaces the map.
   Replace the key, restart, and confirm empty cache/new identity. Inspect browser
   network payloads and diagnostics for credential absence.

Automated coverage includes every selector connection, issue/relation second
pages, shared projects, both relation directions and duplicates, empty/isolated
sets, milestone OR/no-milestone filters, archived/out-of-scope/unreadable endpoints,
raw state metadata, partial fields, malformed pagination, scope changes during
loading, HTTP/GraphQL errors, rate hints/retry bounds, cancellation/timeouts,
redirect refusal, concurrent request bounds, stale timestamps, account/selection
separation, fresh restart caches, late results, review changes and preference
restore/write validation. Validation: `go test -race ./...`, `go vet ./...`,
`go build -trimpath -o bin/ldm ./cmd/ldm`, and repository formatting checks.
