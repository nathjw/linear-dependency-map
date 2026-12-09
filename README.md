# Linear dependency map

One local Go binary with encrypted CLI credential setup and a loopback browser
interface. Authenticated startup connects the saved credential to the Linear
loader, scoped graph analysis and embedded interactive map. Embedded demonstration
fixtures remain available through an explicit `--fixture` option.

See [I1 integration evidence and remaining live check](docs/i1-integration.md).
[A1 credential setup and recovery](docs/a1-runtime.md) documents the store lifecycle;
its identity-only assembly notes describe the earlier A1 build.

## Authenticated use

```sh
go build -trimpath -o bin/ldm ./cmd/ldm
./bin/ldm auth set             # Enter the key only at the private terminal prompt
./bin/ldm serve                # Opens the local browser UI
```

Choose Team → Project → Milestones. Team and project both restrict primary
issues. All (*) includes issues with no milestone; explicit milestones are ORed
and can include No milestone. Completed, cancelled and isolated issues remain
in the map. Direct neighbours outside the selection are labelled context.
Arrows point from blocker to blocked issue. The longest chain measures structural
depth among selected unfinished issues; it is disabled for cycles/incomplete data.

Selections and review mappings persist in `~/.ldm/config.json`. Refresh fetches
new data; failed refreshes retain a visibly stale snapshot and its original time.
`ldm auth clear` removes local credentials without revoking the key in Linear.
Restart `serve` after setting/replacing/clearing a credential.

## Build and run without credentials

Baseline: Go **1.27.1**, Linux amd64 verified. Pinned Go modules supply OS
keyring, terminal input and file locking. No CDN or Node runtime is needed
to run; the Go build downloads dependencies listed in `go.mod`/`go.sum`.
`.go-version`, `go.mod`, and CI select the Go baseline. Go's version directive
is a minimum; use that exact toolchain for reproducible checks.

```sh
go build -trimpath -o bin/ldm ./cmd/ldm
./bin/ldm serve --fixture reference --no-open
```

Open **http://127.0.0.1:8787**. The URL is printed; omit `--no-open` to launch a browser.
`--port 0` chooses a free port; `--port 8788` chooses a different fixed port.
The listener is always TCP/IPv4 `127.0.0.1`. Ctrl-C/SIGTERM shuts it down.
Assets and fixtures are embedded: the executable works outside this checkout.

`./bin/ldm help` lists fixtures. For example:

```sh
./bin/ldm serve --fixture no-milestone --port 8788
./bin/ldm serve --fixture partial --port 8788
./bin/ldm serve --fixture large --port 8788
```

The recorded-case selector shows available expected-output variants. Arbitrary
map selections without recorded expectations return 422. Fixture refresh returns
the same timestamp/data; preferences last for this process only and never touch
`~/.ldm`. Ordinary `serve` requires the saved credential and never silently falls
back to fixtures. There is no environment-variable API key or browser credential
form, and no configurable upstream URL in the CLI.

## Verification

```sh
go version                                      # go1.27.1
test -z "$(gofmt -l cmd internal web/embed.go)"
go vet ./...
go test -race ./...
go build -trimpath -o bin/ldm ./cmd/ldm
node --check web/app.js                          # development only
go test -c -o bin/ldm-integration.test ./cmd/ldm
npm ci --prefix web/tests
(cd web/tests && npx playwright install chromium)
node --test web/tests/browser.test.cjs cmd/ldm/integration.browser.cjs
```

Node/Playwright are development-only test tools; the server never invokes them. In a
restricted workspace, `GOCACHE=/tmp/ldm-go-cache GOTOOLCHAIN=local` can prefix Go
commands. Listener tests need permission to bind local sockets.

## Contracts and platform evidence

Consume **`ldm.v1`** and **`ldm.fixture.v1`**, documented in
[the contract](docs/contract.md) and [fixtures](docs/fixtures.md).
[Ownership and handoff](docs/handoff.md) records the base and release gate.
[Linear schema evidence](docs/linear-schema.md) records public verification and
remaining authenticated checks. Automated tests require no real Linear key.

Credentials use hidden CLI input, validation, AES-256-GCM encrypted
`~/.ldm/credentials.enc`, and a random
encryption key held in the OS keyring. Linux needs a running user-session D-Bus
Secret Service provider such as GNOME Keyring with an available/unlocked login
collection ([keyring prerequisites](https://github.com/zalando/go-keyring#dependencies)).
`internal/credentials.Keyring` is the injectable boundary; the production adapter
uses the OS keyring. Automated service tests use isolated fakes. I1 passed the
real Linux Secret Service smoke test; authenticated live Linear verification
remains pending user credential setup and a known test scope.
No passphrase fallback, OAuth, mutations, exports or background sync is included.
