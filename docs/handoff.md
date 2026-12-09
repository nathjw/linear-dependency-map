# F0 ownership and integration gate

Baseline repository commit: `464e161404bc9703e0b0c1d707d5311412d16d60`
(initial empty repository). F0 releases **ldm.v1 / ldm.fixture.v1**.
The downstream base must be the integrated F0 PR commit on `main`, or a descendant,
not this initial commit or a ready task in another lane. The completion report
records the exact F0 head and, when merged, integration commit. Obtain the common
base with `git rev-parse origin/main` after fetching, and verify it contains F0.

| Owner | Files / responsibility |
| --- | --- |
| Lane 1, A1/A2 | `cmd/ldm`, `internal/credentials`, `internal/linear`, `internal/server`; CLI, secret storage, live loader, API and preference-store implementation |
| Lane 2, B1/B2 | `internal/graph`; normalization/scope, readiness, SCCs, longest chains |
| Lane 3, C1/C2 | `web`; embedded assets, selectors/details, renderer and interactions |
| Shared F0 contract | `internal/contract`, `internal/fixtures`, `docs/contract.md`, `docs/fixtures.md`; coordinate changes across lanes |
| Foundation / integration | `go.mod`, `.go-version`, CI, README, remaining docs; coordinate baseline changes |

Before A1/B1/C1 begin, verify the integrated tree includes `go.mod`,
`internal/contract/model.go`, `internal/contract/services.go`, fixture JSON files,
`web/embed.go`, and contract versions `ldm.v1` / `ldm.fixture.v1`. Run `go test ./...`.
If any prerequisite is absent, stop and report it; do not build against another
lane's unfinished tree. Each lane remains sequential. A2/B2/C2 must all be
integrated before I1; I2 follows I1. F0 does not approve or start dependent tasks.

F0 implements the loopback fixture shell, fixed preview, service injection,
allowlisted preference routes, strict JSON handling, fixture adapters and tests.
It deliberately leaves live auth/loading, browser launch, persisted preferences,
production graph analysis and interactive/automatic layout to their assigned lanes.
The credential interfaces are the only credential implementation in F0.

Baseline: Go 1.27.1, standard library only; no `go.sum` is needed. CI actions are
pinned to immutable commits. There is no installed layout/keyring/terminal library
to pin in F0: the owning lane must pin and license each dependency when introduced,
retain offline browser assets and keep runtime free of Node/CDN requirements.

Validation commands are in README. F0 checks recorded data structure and HTTP
behavior; they are not evidence that B1/B2 algorithms or live Linear access exist.
Linux keyring access, authenticated Linear behavior, browser interactions and the
500/2,000 automatic-layout target remain downstream acceptance checks.
