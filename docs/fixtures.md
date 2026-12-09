# Shared evidence: ldm.fixture.v1

`internal/fixtures/data/*.json` is embedded in the executable. Each file is
`{fixtureVersion,name,description,catalog,cases[]}`. Catalog contains
`identity,teams,projects,milestones`; each case has `{name,input,expected,positions}`.
Input is `contract.GraphInput`; expected is a complete `contract.MapSnapshot`.
Positions are fixed shell-only `{nodeID:{x,y}}` hints, not expected layout results.
Small expectations were authored for these examples, not produced by a production
graph algorithm. Lane 2 should compare its results to them; Lane 3 can directly
render expected outputs without waiting for Lane 2.

Use `fixtures.Names()`, `fixtures.Read(name)` and `fixtures.NewService(name)`.
Service implements both Loader and MapService. It returns copied recorded data;
it never computes or fabricates a map for an unrecorded selection. `refresh:true`
returns the same demonstration snapshot. Switch fixtures by restarting `serve`;
the preview's case selector exercises each recorded selection in one file.

| Fixture | Evidence |
| --- | --- |
| showcase (default for bare `--fixture`) | Fictional parcel tracking rollout: 27 primary issues, 3 external neighbours, 32 links, 7 milestones; branching active/completed chains, review, cancelled/duplicate, unknown state, ready work and a cycle. Select SHIP-104 and toggle Focus view; enable visibility filters for external/cancelled dependencies. |
| reference | 26 issues / 56 blocks from supplied HTML; fixed tier positions |
| no-milestone | All, one milestone, ORed milestones, no milestone only, milestone+unassigned; reject archived/other-team/other-project candidates |
| shared-project | Both teams select one shared project independently; one-hop cross-team context |
| isolated | Unstarted/completed/cancelled nodes survive without edges |
| empty | Complete zero-result graph |
| duplicate-inverse | Same relation observed both ways; two relation IDs collapse to one edge; non-blocking links ignored |
| external-unreadable | Incoming/outgoing context, archived endpoint, unavailable placeholder, excluded second hop |
| workflow-states | Completed clears, cancelled/unknown demand attention, raw labels retained, configured review ID |
| cycles | Two-node SCC plus self-loop |
| partial | Incomplete issue and relation pages; no confident startable claim |
| stale | Failed refresh retains old complete snapshot and its timestamp |
| tied-chains | Diamond dependencies plus a separate isolated node |
| large | Generated deterministically: 500 primary nodes, 2,000 edges, depth 25 |

Reference differences are deliberate: unexplained dashed links become ordinary
blocks; unfinished blockers affect readiness (e.g. OAUTH-17 is blocked by OAUTH-15);
layout uses dependency topology rather than manual tier positions. No screenshot claim of real or current Linear state survives.

## Performance construction v1

`fixtures.Large()` is seed-free and byte-deterministic under Go JSON encoding.
IDs `perf-000` through `perf-499` are divided into 25 layers of 20, all unstarted.
For every source `(layer,col)` with layer 0–23, connect to
`(layer+1,(col+offset)%20)` for offsets 0,1,2,3. Layers 0–3 additionally use offset 4.
Thus `24*20*4 + 4*20 = 2,000` distinct edges; no loops, cycles or hidden endpoints.
Relations/edges have deterministic IDs. The first 20 issues are clear; all others
are blocked. Every maximum path has 25 nodes, and every node/edge belongs to some
maximum path. These closed-form expectations need no general analysis algorithm.

`go test ./internal/fixtures -run 'TestLargeDeterministic|TestFixtureContracts'`
checks repeatability, counts, indegrees and serialization. To obtain JSON, start
`ldm serve --fixture large`, read the recorded selection from preferences, and POST
it to `/api/v1/map`; the response is the same versioned 500/2,000 oracle.

The eventual browser layout target is <2 seconds after data is loaded on an agreed
test machine. F0's fixed-coordinate preview does not measure or prove that target.
C2 must vendor its pinned layout bundle and license, measure actual layout and
interaction, and expose progress/cancellation for larger selections.
