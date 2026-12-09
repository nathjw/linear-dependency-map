# I1 assembly and verification handoff

Evidence recorded 9 December 2026 (Australia/Brisbane). Implementation started
only after common base `243caca9262103eef3fa7dc6d5356dc3754b129c` contained all gates:
A2 `1b57330` (#6), B2 `cb692e8` (#5), and C2 `243caca` (#7). The contract versions
remain **ldm.v1 / ldm.fixture.v1**. Earlier I1 attempts correctly stopped while
C2 was missing. No replacement components or contract extensions were introduced.

## Application assembly

`cmd/ldm` now connects the encrypted credential store to `linear.Client`,
`graph.Builder`, `graph.Analyzer`, `server.MapService`, `server.FilePreferences`
and the embedded C2 UI. The identity-only A1 adapter is removed. Auth validation
and all loading remain read-only; only Go holds the Linear key. The CLI has no
upstream URL override, environment-key setup or browser credential input.

Ordinary `serve` requires and validates the saved credential, then uses live
selectors/maps. It never falls back to demonstration data. Only explicit
`--fixture NAME` uses recorded outputs and memory-only preferences; this path
never opens the credential or persisted-preference stores. Live mode omits the
fixture-only demo endpoint. Key changes require a process restart; graph caches
start empty, while selection/review preferences survive in `~/.ldm/config.json`.

The HTTP response deadline is now five minutes, allowing the existing bounded
identity verification (up to two minutes) followed by map loading/analysis (up to
two minutes) to return. The previous 30-second write deadline could expire while
A2 was still doing permitted work. Upstream request timeouts, concurrency bounds,
request cancellation, loopback binding and graceful shutdown remain in effect.

## Evidence boundaries

| Check | Result and evidence type |
| --- | --- |
| CLI auth → encrypted file → separate process → serve | Passed with synthetic credential, temporary FileStore and test-only persistent fake keyring. New subprocesses perform auth and two successive serve runs; cache reload and persisted preferences are verified. |
| Real Linux desktop keyring | **Passed**, opt-in `TestOSKeyringSmoke`, 9 December 2026. Production OSKeyring/Secret Service adapter stored, read, deleted and confirmed removal of a random disposable 32-byte value. No real Linear key or application keyring account was used. Provider brand was not identified. |
| Locked/missing/tampered store and rejected key | Passed automated tests, including rejected/locked/tampered startup without a listener, invalid replacement preservation, clear retaining preferences, and provider-error redaction. Locked/unavailable providers are simulated; the user's real keyring was not deliberately locked. |
| Linear loader → graph → HTTP → browser | Passed with fake GraphQL upstream and production assembly. This is **not live Linear evidence** even though loader metadata correctly says `source: linear`. |
| Known live Linear selection and blocker direction/counts | **Pending user action. No live pass claimed.** No saved credential existed when checked. No live issue IDs/content were queried or included in this report. |
| Literal IPv4/local assets | Passed real listener tests for `127.0.0.1`, origin protections, embedded asset retrieval and browser request-origin checks. Production assets and Dagre worker/bundle load locally. |
| Secret separation | Passed synthetic canary checks across browser requests/responses, subprocess diagnostics, encrypted file and upstream error handling; no real secret was inspected or recorded. |

The fake GraphQL adapter translates F0 input data into upstream wire responses;
it never returns a precomputed map. Production loader/builder/analyzer outputs
are compared with F0's independent expected nodes, edges, counts, selection,
readiness, cycles and longest-chain results for reference, all five milestone
variants, shared-project teams, workflow states, external/unavailable endpoints,
cycles, tied chains, duplicate/inverse relations, isolated, empty and partial data.
The loader's existing tests separately cover pagination, rate limits, HTTP/GraphQL
errors, archived neighbours, relation directions and bounded concurrency.

Additional assembly tests prove cached reads, explicit refresh, original timestamps
on stale fallback, revocation of fallback after credential rejection, cancellation
of an old selection by a newer one, and shutdown while an upstream request is
pending. Separate-process tests prove saved preferences and an empty restart
cache. Existing hidden-terminal tests cover echo suppression and restoration;
the subprocess integration test injects a synthetic prompt, not a real terminal.

## Automated verification

Passed on Linux amd64, kernel `7.3.0-11-generic`, Go **1.27.1**, Node **24.23.0**:

```sh
go test -race ./...
go vet ./...
go build -trimpath -o bin/ldm ./cmd/ldm
go test -c -o bin/ldm-integration.test ./cmd/ldm
npm ci --prefix web/tests
(cd web/tests && npx playwright install chromium)
node --test web/tests/browser.test.cjs cmd/ldm/integration.browser.cjs
git diff --check
test -z "$(gofmt -l cmd internal web/embed.go)"
```

Browser result: **31/31 passed**, Playwright Chromium **159.0.8154.6**, headless.
27 existing C1/C2 regressions plus four assembled-service cases cover selectors,
strict team scope, All/milestone OR/No milestone, direct details and highlights,
refresh, remembered scope, external/unavailable labels and cycle direction.
Existing tests cover rapid/late selections, failed refresh/stale snapshots,
worker cancellation, pan/zoom/fit, keyboard focus, mobile width and local assets.
CI now builds the test executable and runs both browser suites as well as Go checks.
No test executable or fake-provider interface ships in `bin/ldm`.

The browser suite initially found two test defects (response-body cleanup and an
All-vs-explicit-milestone mismatch); both were corrected before the passing run.
No frontend production change was required. Graph and web component ownership
was preserved; integration coverage lives under `cmd/ldm`.

The first CI run exposed a subprocess-test output framing bug: the startup URL
could arrive in the same pipe read as the preceding message, or span multiple
reads. The capture helper now buffers complete lines. A deterministic regression
reproduced the lost URL before the fix and checks joined/split chunks afterward;
startup timeouts also include captured synthetic-process diagnostics.
The parser/restart cases passed ten repetitions under `-race`, followed by the
full Go race suite, vet, formatting and diff checks.

Real desktop smoke command (passed independently of the fake-provider suites):

```sh
LDM_KEYRING_SMOKE=1 go test ./internal/credentials \
  -run '^TestOSKeyringSmoke$' -count=1 -timeout=30s -v
```

The separate Linux test using a private fake Secret Service still skips when
`dbus-daemon` is absent. The real desktop Secret Service was available for the
smoke test despite that command not being installed in this execution environment.

## Performance

Synthetic `large` fixture, exactly **500 primary issues and 2,000 edges** each run.
Intel Core i9-13900HX, 32 logical CPUs; Chromium at 1440×1100, no CPU throttling,
shared Linux host. Five page loads create fresh workers; caches may warm. Network
loading is excluded. The end-to-end measure runs from accepted parsed snapshot
through worker startup/layout/transfer, DOM insertion and two animation frames
(first paint opportunity, not a compositor timestamp).

| Run | Worker layout | Snapshot to paint opportunity |
| --- | ---: | ---: |
| 1 | 233.9 ms | 318.7 ms |
| 2 | 197.4 ms | 259.7 ms |
| 3 | 188.2 ms | 257.7 ms |
| 4 | 189.7 ms | 257.1 ms |
| 5 | 188.8 ms | 251.2 ms |

All five meet the two-second target here. This measures fixture rendering, not
live Linear fetch performance. Use `LDM_PERFORMANCE_FILE=/absolute/file.json`
with the browser command to record new timing samples. Hardware-independent
thresholds are deliberately not asserted in CI.

## Exact remaining live check for I2

I1's live acceptance remains incomplete until this check is recorded. I2 has not
been started or approved by this work.

1. In the user's Linux desktop terminal, run `./bin/ldm auth set`; enter the real
   key only at the application's hidden prompt, never in task chat, arguments,
   environment variables, files supplied to tests or browser forms. Exit that
   command, then start a new process with `./bin/ldm serve`.
2. Choose a known accessible team/project with a known blocker → blocked pair
   and at least one incoming/outgoing endpoint outside the selected team,
   project or milestone. Compare primary IDs, counts, edge direction and direct
   context with Linear under that account's actual visibility. Keep issue IDs,
   names, titles and payloads local; report only comparison outcomes and counts.
3. Check All, multiple milestones and No milestone; include completed, cancelled
   and isolated issues where available. Confirm strict team filtering in a shared
   project. Record unavailable live scenarios (unknown states, cycles, unreadable
   endpoints, >50-item pages) rather than claiming they were exercised.
4. Refresh, confirm fresh timestamps, restart and verify remembered selection;
   induce a connectivity failure and confirm visibly stale data retains its time.
   Rapidly change selections and verify the final scope. Confirm real browser
   traffic contains no credential and only local UI asset requests. Avoid saving
   payloads/screenshots containing sensitive issue content in evidence files.
5. Record the live comparison, browser/platform, data-loading duration and any
   visibility/pagination limits. Use a deliberate invalid replacement only if
   desired; automated rejection tests already prove preservation. Do not revoke
   a working Linear key just to exercise failure handling.

Remaining limitations: live Linear counts/edge semantics, permissions and fetch
latency are unverified; Firefox/WebKit and assistive-technology coverage are not
claimed. The existing service allows one active map load across tabs, so another
tab can cancel it; persisted preferences are last-writer-wins across processes.
No broader account/profile, background sync, mutation or export support was added.
