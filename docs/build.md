# Local builds

## Linux

Build on Linux with **Go 1.27.1 or a newer 1.27 patch release** on PATH, Bash,
GNU coreutils/findutils, GNU tar and gzip. The version in `.go-version` is the
minimum patch release, matching the Windows build. Older versions, prereleases
and different major/minor versions are rejected; the script does not download
or select another Go toolchain.
Install a supported version from a trusted distribution or the
[official version archive](https://go.dev/dl/#go1.27.1), following the
[Linux installation instructions](https://go.dev/doc/install). Put that
installation's `bin` directory on PATH and verify `go version` first.

```sh
go version                            # e.g. go1.27.4 linux/amd64
bash scripts/build.sh
python3 scripts/verify-package.py bin/ldm
```

Outputs are `bin/ldm` and `bin/ldm-linux-amd64.tar.gz`. Python 3 is used only for
the optional package check. The binary needs no Go, Python, Node or build tree
at runtime. See [operator setup](operator-guide.md).

`BUILDINFO.txt` records the Go version actually used. To require the exact
version in `.go-version` for reproducible builds, use:

```sh
bash scripts/build.sh --exact-toolchain
```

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

## Windows

Use **Windows PowerShell 5.1** or **PowerShell 7** with **Go 1.27.1 or a newer
1.27 patch release** (such as 1.27.4) on PATH.
Install the Windows amd64 Go distribution from the
[official version archive](https://go.dev/dl/#go1.27.1) and open a new terminal.
No Bash, GNU utilities, Node, Python or C compiler is required.

```powershell
go version                            # e.g. go1.27.4 windows/amd64
.\scripts\build.ps1
.\bin\ldm.exe help
.\bin\ldm.exe serve --fixture reference --no-open
```

If local script execution is disabled, invoke the reviewed script with a
process-only policy override (subject to your organisation's Group Policy):

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\scripts\build.ps1
```

The script can be invoked from any directory. It restores the caller's working
directory and Go environment variables, even after a failed build. It uses the
same module and asset checks as the Linux script, with
`GOOS=windows`, `GOARCH=amd64`, `GOAMD64=v1` and `CGO_ENABLED=0`.
The pinned asset files retain their original bytes on new Windows Git checkouts.
An older checkout may still contain CRLF line endings. If an asset's checksum
differs, the script converts CRLF pairs to LF in memory and checks the pinned
digest again. Only an exact match is written back to that asset before building,
so the executable and package contain the original pinned bytes. Other changes
still stop the build and leave the mismatched file untouched; inspect or restore
that file from a trusted source rather than changing the checksum manifest.
For offline builds after populating the module cache, set `$env:GOPROXY = 'off'`
before running the script.

The version in `.go-version` is the minimum patch release for Windows builds.
Older versions, prereleases and different major/minor versions are rejected;
the script does not download or select another Go toolchain. `BUILDINFO.txt`
records the version actually used. To require the exact pinned toolchain for
reproducible builds, use:

```powershell
.\scripts\build.ps1 -ExactToolchain
```

The Linux script has the same policy, with `--exact-toolchain` for exact-version
builds. Builds made with different Go patch releases are not expected to produce
identical binaries.

Outputs are `bin/ldm.exe` and `bin/ldm-windows-amd64.zip`. The ZIP contains a
`ldm-windows-amd64` directory with the executable, guides, licences, module
records, `ASSETS.sha256`, `BUILDINFO.txt` and `SHA256SUMS`. Keep the licence
records when distributing it. Each checksum uses a path relative to that
directory; `ASSETS.sha256` instead describes the source checkout's assets.
The executable embeds its runtime assets and needs no build tools at runtime.

ZIP entries have sorted paths and fixed timestamps/attributes. Repeat builds
with identical source bytes and the same Go and PowerShell/.NET versions can
be compared using:

```powershell
Get-FileHash .\bin\ldm.exe, .\bin\ldm-windows-amd64.zip -Algorithm SHA256
```

Archive equality across different .NET versions or different checkout line
endings is not promised. The Linux `verify-package.py` shutdown/pipe checks are
Linux-only. Windows CI checks packaging and fixture startup; authenticated live
Linear use and Windows credential storage still require desktop validation.
Run `.\scripts\test-build.ps1` from a Windows checkout for the package and fixture
smoke checks used by CI, including repeatability and failed-build preservation.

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
node --test web/tests/snapshot.test.cjs web/tests/layout.test.cjs web/tests/browser.test.cjs cmd/ldm/integration.browser.cjs
```

Node/Playwright are development-only dependencies, pinned in
`web/tests/package-lock.json`; they are absent from the package. Socket tests
need local binding permission. In restricted workspaces set a writable
`GOCACHE`, for example `/tmp/ldm-go-cache`, and `GOTOOLCHAIN=local`.
The opt-in real keyring smoke command and live-validation procedure remain in
[I1's evidence](i1-integration.md). Do not supply a real API key to tests.

[I2 completion notes](i2-packaging.md) record exact platform, commands and results.
Linux amd64 remains the validated live-operation target. Windows amd64 packaging
does not establish authenticated runtime/keyring support on Windows.
