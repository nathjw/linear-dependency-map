# C2 dependency map: implementation and verification

Verified 9 December 2026 (Australia/Brisbane). Prerequisites are integrated:
F0 `2feb390` (`ldm.v1` / `ldm.fixture.v1`) and C1 `b24c945`.
Changes stay under `web`; no shared contract, backend or graph analysis changes.

## Rendering and navigation

- Plain JavaScript, HTML buttons and SVG paths. The Go binary embeds the pinned
  Dagre 1.1.8 browser bundle and both MIT licences. Provenance, tarball integrity
  and bundle checksum are recorded in [vendor/README.md](vendor/README.md).
- Top-to-bottom placement; routed connectors have rounded bends and explicit
  arrowheads. Edges always use original blocker → blocked endpoints, including
  cycle back edges and self loops. No second dependency kind or dashed edge is
  inferred from the reference HTML.
- The reference's dark surface, compact rounded cards, green/blue/purple/peach/
  grey palette and red incoming/green outgoing emphasis are retained. Additional
  labels distinguish cancelled, unknown, attention, context and cycle states.
  Status/readiness/chain/cycle data come from the server without reclassification.
- Started/review cards retain their colour and show blocker counts; uncertainty
  is explicit. External/unavailable cards are subdued and labelled. Long titles
  truncate on cards and remain complete in C1's panel and accessible card name.
- Hover/focus traces only direct neighbours. Click or Enter/Space pins the issue
  and opens C1's details; white outlines identify the pin. Escape clears it and
  returns focus through C1. Search moves the camera through identifier/title
  matches without removing graph members or changing the pin. Enter opens the
  current match; Up/Down and result buttons move between matches.
- Drag background to pan; wheel and buttons zoom around the pointer/centre.
  Focused-map arrow keys pan, +/- zoom, Home fits. Fit shows the entire graph;
  an overview can make text small. Initial view keeps at least 70% scale, and
  card focus/search/pin moves to at least 90% for reading. Larger maps extend
  beyond the viewport; use pan/search or Fit, with no graph truncation.
- Viewport responds to window/panel changes and supports vertical resizing.
  Resizing preserves the pin and recentres it. Same-geometry refreshes retain
  the camera; layout results from superseded scopes or cancelled jobs are ignored.
- Amber highlights the server's union of all tied longest chains only when
  analysis is available. Disabled/empty reasons and stale analysis are visible.
  Pink edges and numbered badges identify server-reported cycles.

## Worker lifecycle and performance

Dagre runs off the main thread. Stage, complete node/edge counts and elapsed time
remain visible while arranging the map. Cancel terminates the worker; Retry
restarts it. Each job has a generation guard, including messages already queued
before termination. A worker failure is explicit and retains the snapshot in the
shell for retry/details. There is no selection-size limit or silent truncation.

Small maps (≤120 nodes and ≤500 edges) use network-simplex to reduce layout width.
Larger maps use the faster longest-path ranker. This is a placement optimisation,
not the domain's longest-chain calculation; all nodes and edges remain present.

Recorded machine: Intel Core i9-13900HX (32 logical CPUs), x86-64 Linux
7.3.0-11-generic. Browser: Playwright Chromium **159.0.8154.6**, headless,
1440×1100 CSS pixels, default device scale and no CPU throttling. Shared host;
not an isolated hardware benchmark. No live Linear data or credentials used.

F0's deterministic `large` fixture: **500 selected issues, 2,000 edges**, five
page loads, a new worker each time; later loads may benefit from browser/OS
caches. Timing starts when C1 accepts the parsed snapshot (network time excluded).
The end-to-end reading includes rendering setup, worker startup/import, message
transfer, Dagre, DOM insertion and two animation frames to give the browser a
first-paint opportunity. It is not an instrumented compositor paint timestamp.

| Run | Worker layout | Snapshot to paint opportunity |
| --- | ---: | ---: |
| 1 | 259.5 ms | 345.8 ms |
| 2 | 193.8 ms | 264.3 ms |
| 3 | 208.6 ms | 268.9 ms |
| 4 | 267.9 ms | 340.2 ms |
| 5 | 206.8 ms | 288.7 ms |

All five met the two-second target on this setup. Each run asserted exactly 500
cards and 2,000 paths. Other machines, larger graphs or long-distance dense edges
can take longer; the worker and cancellation remain available. Timing is recorded
as diagnostic evidence rather than a flaky machine-independent test threshold.

## Acceptance checks

All **27 Chromium browser tests** pass: the 17 C1 scenarios plus C2 checks for:

- Reference arrow direction, routed curves, direct-neighbour hover and keyboard
  focus, persistent pin, full titles and Escape focus return.
- Real mouse down/up after Fit at less than 70% zoom and on a partially clipped
  card. Pointer focus leaves the camera and viewport scroll stationary until
  activation; subsequent Tab focus still reveals the card at readable scale.
  Both click regressions failed before the pointer-focus fix and pass after it.
- Isolated/disconnected issues, cycles and self loops. Every cycle route's first
  and last point is verified against its original source and target boundaries.
- Server-authoritative colours and blocker badges; external/unavailable cards;
  partial snapshots; all tied chain branches and disabled/empty explanations.
- Pan, wheel/button zoom, fit, multiple search results, window/viewport resizing,
  same-geometry refresh, pin retention and mobile page width (390×844).
- Cancellation and obsolete layout messages: a real worker's response is held
  and deliberately delivered after termination or a scope change.
- Local asset/worker loading only, pinned bundle checksum, and C1's text-safe
  issue rendering and allowlisted HTTPS Linear links.

Go build, `go vet ./...`, `go test -race ./...`, JavaScript syntax checks and
`git diff --check` also pass. Sandbox restrictions on the default Go cache and
test sockets were handled with a writable cache and permitted loopback access;
they were not treated as application failures.

Visual inspection compared the supplied PNG/HTML with the reference overview
and pinned-detail screenshots, plus cycle, external and large focused views.
Placement is intentionally automatic, not the reference's manual tiers.
The fixture's authoritative readiness changes OAUTH-17 to blocked; longest-chain
highlights use unfinished issues/all ties, not the source's manually marked path.
Normal edges remain muted; pin/focus makes the direct arrows clearly visible.

## Reproduce

```sh
go build -trimpath -o bin/ldm ./cmd/ldm
npm ci --prefix web/tests
(cd web/tests && npx playwright install chromium)
node --test web/tests/browser.test.cjs
go vet ./...
go test -race ./...
```

Optional `LDM_SCREENSHOTS=/absolute/existing/directory` saves inspected views;
`LDM_PERFORMANCE_FILE=/absolute/file.json` saves the five raw timing samples.
Tests require local socket/browser access. Node/Playwright are development-only;
the built application needs neither. Firefox/WebKit, assistive technology testing
and real Linear integration remain integration checks for I1, not demonstrated
by this fixture-only run. No later package was started or approved.
