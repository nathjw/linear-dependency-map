# Reproducible local build

Build on Linux with **Go 1.27.1** on PATH, Bash, GNU coreutils/findutils, GNU tar
and gzip. The exact Go version is pinned in `.go-version` and `go.mod`; the build
script refuses other versions rather than downloading another toolchain.
Install 1.27.1 from a trusted distribution or the
[official version archive](https://go.dev/dl/#go1.27.1), following the
[Linux installation instructions](https://go.dev/doc/install). Put that
installation's `bin` directory on PATH and verify `go version` first.
Go's `go` directive alone is a minimum, not an exact-version lock.

```sh
go version                            # go1.27.1 linux/amd64
bash scripts/build.sh
python3 scripts/verify-package.py bin/ldm
```

Outputs are `bin/ldm` and `bin/ldm-linux-amd64.tar.gz`. Python 3 is used only for
the optional package check. The binary needs no Go, Python, Node or build tree
at runtime. See [operator setup](operator-guide.md).

The script downloads the versions in `go.mod`/`go.sum`, runs `go mod verify`,
checks that the module lock inputs did not change, and verifies the pinned Dagre
bundle/licence SHA-256 digests in `scripts/assets.sha256`. It never updates dependency versions or
rebuilds JavaScript. The only initial network requirement is downloading Go
modules; with a populated cache, `GOPROXY=off bash scripts/build.sh` builds offline.
For a clean-cache check:

```sh
ldm_cache=$(mktemp -d)
GOMODCACHE="$ldm_cache/modules" GOCACHE="$ldm_cache/build" bash scripts/build.sh
```

The effective binary build is:

```sh
GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOEXPERIMENT= GOFIPS140=off \
GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 \
go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= \
  -o bin/ldm ./cmd/ldm
```

Path trimming, disabled VCS stamping and an empty build ID remove checkout-path
and dirty-tree differences. CGO is disabled: this Linux binary has no dynamic
libc dependency, but live operation still needs OS services/certificates described
in the guide. Default architecture level is amd64 v1. Build with the same trusted
toolchain and unchanged source/dependency bytes; a different Go distribution or
changed source is not covered by a byte-for-byte reproducibility claim.

The archive normalizes ordering, modes, owner/group, timestamps and gzip headers.
It includes guides, complete module/asset licences, `go.mod`, `go.sum`, `.go-version`,
`ASSETS.sha256` (paths relative to the source checkout), `BUILDINFO.txt`, and a
`SHA256SUMS` for all packaged files. Keep licences with any copy you distribute.
No source revision/time is injected; retain the source commit alongside the
package separately. Checksums detect changed files, not publisher identity.

To compare two identical source trees (the second may be a clean source archive
without Git metadata), run the script in each and compare:

```sh
sha256sum bin/ldm bin/ldm-linux-amd64.tar.gz
```

`verify-package.py` copies only the executable into a temporary directory outside
the source checkout. It starts an explicit fixture server there, verifies every
embedded UI/vendor file byte-for-byte against the source inputs, exercises the
fixture map API, and checks SIGTERM/Ctrl-C shutdown and restart on the same port.
It does not use the user's credentials or desktop keyring. A missing embed or a
runtime asset-path dependency causes failure.

## Development checks

```sh
test -z "$(gofmt -l cmd internal web/embed.go)"
go vet ./...
go test -race ./...
bash scripts/build.sh
python3 scripts/verify-package.py bin/ldm
go test -c -o bin/ldm-integration.test ./cmd/ldm
npm ci --prefix web/tests
(cd web/tests && npx playwright install chromium)
node --test web/tests/browser.test.cjs cmd/ldm/integration.browser.cjs
```

Node/Playwright are development-only dependencies, pinned in
`web/tests/package-lock.json`; they are absent from the package. Socket tests
need local binding permission. In restricted workspaces set a writable
`GOCACHE`, for example `/tmp/ldm-go-cache`, and `GOTOOLCHAIN=local`.
The opt-in real keyring smoke command and live-validation procedure remain in
[I1's evidence](i1-integration.md). Do not supply a real API key to tests.

[I2 completion notes](i2-packaging.md) record exact platform, commands and results.
Only Linux amd64 is packaged/supported here; cross-compilation alone is not
evidence of runtime/keyring support elsewhere.
