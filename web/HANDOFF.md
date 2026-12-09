# C1 browser shell — ldm.v1

C1 builds on integrated F0 commit `2feb39027e73e9f696964a9e0eba56ee1f23a7f6`
and consumes `ldm.v1` / `ldm.fixture.v1` unchanged. All changes are under `web`.
C2 now embeds `index.html`, `style.css`, `graph.css`, `app.js`, `graph.js`,
`layout-worker.js` and the pinned `vendor` assets. See [C2 verification](C2-VERIFICATION.md).
No CDN, host callback, icon library, browser credential or Node runtime is
required. CSS variables are defined locally for the status palette.

## Browser behavior

Team and project are native single selects. Changing either clears its dependent
controls, pinned issue and previous map immediately. Milestones are native
checkboxes: All (*) includes unassigned issues; explicit choices are ORed;
No milestone can be combined with explicit IDs. Unchecking every option clears
the map and prompts for a choice, without requesting an invalid/whole-project map.

Saved selections are validated against each accessible selector catalog in turn.
An unavailable team/project clears that choice and its children. Any unavailable
saved milestone clears the entire milestone choice and asks the user to choose;
it does not silently remove a restriction and broaden the scope. New projects
start with an empty explicit milestone set. Empty catalogs and selector errors
have distinct messages. Retry repeats the failed stage (startup restore retries
from startup). Cancellation is available during startup, selector and map loads.

Requests use same-origin fetch and AbortController. A generation guard covers
startup, selector and map responses, including transports that ignore abort.
Map responses must also echo the requested full selection. A new scope removes
old data; refreshing the same scope retains its snapshot, pin and timestamps.
Failure/cancellation marks retained data stale. API metadata supplies fetched
and last-complete-success times; fixture refresh does not advance those times.
Partial/stale selector and graph metadata remain visible. Empty results do not
claim absence of hidden or incomplete dependencies.

Preferences are loaded before any write. PUT preserves the loaded `review`
mapping. Writes are serialized and pending selections coalesced so older writes
cannot finish after newer writes from this page. Incomplete/cleared selections
save `selection:null`. A failed preference read disables saving for that page
until reload, preserving other settings; write failures are visible and the next
selection change retries. Browser storage is not used.

Search matches identifiers and full titles, case-insensitively, including context
and unavailable nodes. The pin remains independent of search. Cards and relation
links are buttons; Enter/Space opens details, focus moves to the full title,
and Escape/Close returns focus to the opener (or a surviving card/search control).
Details show raw status name/type, assignee, milestone, readiness, direct incoming
and outgoing neighbors. Context is labeled and never claims its own relation list
is exhaustive. Missing endpoint identity is never invented. Unknown milestone
names retain their ID with a name-unavailable label. All data uses textContent;
Open in Linear requires HTTPS, exact `linear.app` hostname, no credentials or port,
and opens with `noopener noreferrer`.

## C2 integration surface

`app.js` owns selectors, requests, preferences, search and details.
`graph.js` renders the map using the unchanged selection/detail callbacks:

```js
renderMap(document.getElementById("map"), state, selectIssue, emptyPrompt);
```

The renderer lays out dependency islands with Dagre, then packs them alongside
isolated cards into rows and columns shaped for the map viewport. It compares
packing widths to maximize fitted zoom (up to 100%); unrelated issues form a grid.
Completed groups get first choice of upper space, followed by cancelled, review,
started and queued groups. Milestone IDs group ties. Dependency direction takes
precedence over progress order inside an island, and arrows retain their endpoints.

Layout runs in a cancellable worker, independent of optional fixture positions.
The initial view fits every card. Pan, zoom and resize preserve the camera;
explicit **Fit map** repacks when the viewport size has changed. The renderer
caches geometry across non-geometry publications and same-geometry refreshes;
status or milestone changes participate in the layout key, while search and pins
never trigger a new layout. `snapshotReceivedAt` is a browser-only performance timestamp
recorded when the shell accepts a map response, never part of `ldm.v1`.

`window.ldm` exposes:

- `getState()`: independent structured copy of the current state.
- `subscribe(listener)`: immediately publishes a state copy, then every change;
  returns an unsubscribe function. Subscribers cannot mutate the shell's data.
- `selectIssue(id, {focusDetails: true})`: pin a known stable node ID and show
  details; returns false for absent IDs. Hover should not pin. Pass false when
  the renderer needs to keep keyboard focus on a card.
- `clearPinnedIssue()`: clear pin, close details and restore focus.
- `setSearch(query)`: update the shared query and matching node IDs.
- `refresh()`, `cancel()`: use the shared request lifecycle.

Relevant state fields: `selection` (null if incomplete), `snapshot` (the unchanged
MapSnapshot), `pinnedIssueId`, `query`, `matchingIds`, `phase`
(`loading|ready|error|cancelled`), `pending` (`startup|projects|milestones|map|""`),
`stale` (API stale OR failed/cancelled local refresh), `error`, `message`,
selector catalogs, and optional `demo`. Pins are cleared on scope change and if
removed by a refreshed snapshot. C2 should use `state.stale`, not just metadata,
for freshness labels. State publications also occur for preference feedback;
cache layout by snapshot, rather than re-laying out on every publication.
Cards use `issue-${node.id}` to retain the shell's focus-return fallback.

## Verification

Development-only browser dependencies are pinned/locked under `web/tests` and
are not embedded or needed to build/run the application. From the repository root:

```sh
go build -trimpath -o bin/ldm ./cmd/ldm
npm ci --prefix web/tests
(cd web/tests && npx playwright install chromium)
node --test web/tests/layout.test.cjs web/tests/browser.test.cjs
```

The runner starts isolated real Go fixture servers on `127.0.0.1` with ephemeral
ports and closes each after testing. `LDM_BINARY=/absolute/path/ldm` can select
an existing build; `LDM_PLAYWRIGHT_MODULE=/absolute/path/to/playwright` can use an
already installed test dependency. No Linear credential is required. Browser
route interception adds failures, delays, deleted preferences and malicious
text/URLs to the F0 fixture responses; normal selection assertions use the actual
fixture API. The late-response tests deliberately ignore AbortSignal in the
transport while still checking cancellation and generation guards.

Acceptance coverage includes all/OR/unassigned semantics; Team as a primary
filter; dependent resets; invalid restored team/project/milestones; review-map
preservation and ordered saves; preference failures; initial loading; empty
catalogs/results; error/retry; partial/stale data and timestamp retention; late
map/project/milestone responses; cancellation; wrong effective selection;
unsupported fixture choices; search, long titles, raw unknown status, text and
link safety; direct context/unavailable navigation; focus return; and no-demo
operation/C2 hooks. Desktop 1440×1100 and mobile 390×844 layouts were inspected.

## Remaining C2 / I1 assumptions

- C2 implements automatic layout, pan/zoom/fit, hover/focus edge highlights and
  cycle/chain visuals. Its browser coverage and measured 500-node/2,000-edge
  performance are recorded in [C2 verification](C2-VERIFICATION.md).
- The API must keep full selector membership, effective map selection, stable IDs,
  explicit nulls/arrays, safe error envelopes and completeness metadata as frozen
  by F0. No server routes, graph algorithms or persistence adapters changed here.
- Only recorded F0 selections can return maps; others correctly show the fixture
  API's 422 explanation. New unrecorded choices require Lane 1's live service.
- Fixture preferences last for the Go process. I1 should verify disk persistence,
  restart, deleted/inaccessible live scope, live error cancellation and stale
  cache behavior with Lane 1, plus the user's known project. No live key was used.
- v1 has no preference revision or per-field PATCH. Writes are ordered within
  this page and preserve the loaded review mapping; concurrent browser tabs or
  other settings writers still have last-writer-wins semantics.
- Milestone names are available for the selected project only. External unknown
  names are labeled rather than requiring a new endpoint or recursive fetch.
- Browser automation ran in Chromium on Linux; Firefox, WebKit, screen-reader
  testing and real Linear integration remain I1 checks.
