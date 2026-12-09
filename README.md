# Linear dependency map

One local Go binary with encrypted CLI credential setup and a loopback browser
interface. A1 provides real identity validation and secure startup; full Linear
selectors/map loading and interactive graph layout arrive in later packages.
Embedded demonstration fixtures remain available without credentials.

See [A1 setup, recovery and verification](docs/a1-runtime.md) for `ldm auth set`,
`ldm serve`, `ldm auth clear`, and the remaining I1 desktop-keyring check.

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
`~/.ldm`. Live `serve` loads the key saved by `ldm auth set`. In A1, live identity
is available while selectors/map calls explicitly report unavailable until A2.
There is no environment-variable API key or browser credential form.

## Verification

```sh
go version                                      # go1.27.1
test -z "$(gofmt -l cmd internal web/embed.go)"
go vet ./...
go test -race ./...
go build -trimpath -o bin/ldm ./cmd/ldm
node --check web/app.js                          # optional local syntax check
```

Node is only a development syntax checker; the server never invokes it. In a
restricted workspace, `GOCACHE=/tmp/ldm-go-cache GOTOOLCHAIN=local` can prefix Go
commands. Listener tests need permission to bind local sockets.

## Downstream gate

Consume **`ldm.v1`** and **`ldm.fixture.v1`**, documented in
[the contract](docs/contract.md) and [fixtures](docs/fixtures.md).
[Ownership and handoff](docs/handoff.md) records the base and release gate.
[Linear schema evidence](docs/linear-schema.md) records public verification and
remaining authenticated checks. No real API key is needed for F0.

A1 implements `ldm auth set`, `ldm auth clear`, and identity-only live `serve`: hidden CLI
input, validation, AES-256-GCM encrypted `~/.ldm/credentials.enc`, and a random
encryption key held in the OS keyring. Linux needs a running user-session D-Bus
Secret Service provider such as GNOME Keyring with an available/unlocked login
collection ([keyring prerequisites](https://github.com/zalando/go-keyring#dependencies)).
`internal/credentials.Keyring` is the injectable boundary; the production adapter
uses the OS keyring. A1 automated tests use isolated fakes; the opt-in desktop
smoke check in the handoff remains for I1.
No passphrase fallback, OAuth, mutations, exports or background sync is included.
