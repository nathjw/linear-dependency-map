# Linear dependency map

F0 foundation: one Go binary serving **demonstration data**, with no live Linear
connection or credential access. The fixed preview follows the supplied dark,
pastel-card reference. Real loading, credentials and interactive graph layout are
later packages.

## Build and run without credentials

Baseline: Go **1.27.1**, Linux amd64 verified. F0 uses only the standard library;
no Go modules, browser libraries, CDN, Node runtime or package install is needed
to build/run. `.go-version`, `go.mod`, and CI select the Go baseline. Go's version
directive is a minimum; use that exact toolchain for reproducible checks.

```sh
go build -trimpath -o bin/ldm ./cmd/ldm
./bin/ldm serve --fixture reference --no-open
```

Open **http://127.0.0.1:8787**. F0 prints the URL and does not launch a browser.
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
`~/.ldm`. `serve` without `--fixture` and `auth set/clear` fail explicitly in F0.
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

A1 will implement `ldm auth set`, `ldm auth clear`, and live `serve`: hidden CLI
input, validation, AES-256-GCM encrypted `~/.ldm/credentials.enc`, and a random
encryption key held in the OS keyring. Linux needs a running user-session D-Bus
Secret Service provider such as GNOME Keyring with an available/unlocked login
collection ([keyring prerequisites](https://github.com/zalando/go-keyring#dependencies)).
`internal/credentials.Keyring` is the injectable boundary. F0 does not install a
keyring, select a third-party adapter, prompt for a key or access any credentials.
No passphrase fallback, OAuth, mutations, exports or background sync is included.
