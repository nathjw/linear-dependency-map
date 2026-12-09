# I2 packaging completion and evidence

Recorded 9 December 2026 (Australia/Brisbane). I1 was integrated at
`b75cf4d1c97f81c647ed2fe573d9ae32fb64856e` before I2 started. Its application
assembly, browser tests and `docs/i1-integration.md` were present. The saved
I2 task type is Implementation. Contracts remain **ldm.v1 / ldm.fixture.v1**.

## Delivered

- `scripts/build.sh`: exact Go-version check, verified pinned module and asset
  inputs, deterministic Linux amd64 executable and local tar.gz package.
- `scripts/verify-package.py`: run only a copied executable from a directory
  outside the checkout; check all embedded files, a fixture map and shutdown.
- [Operator guide](operator-guide.md), [build guide](build.md), updated README,
  [dependency provenance/notices](third-party-notices.md), Go/vendor licences
  and patent grant. Original Dagre/Graphlib licences are retained and packaged.
- CI uses the same build and package verification commands. This local-only
  change has not been submitted to hosted CI.

There are no runtime/contract changes, new module versions, frontend build steps,
CDN requests, database/container services or additional executable dependencies.
The credential helper re-executes the same Go executable. The original runtime
still requires the desktop keyring, system CA certificates and a browser.

The task brief explicitly forbids publication without separate authorization.
Changes are kept local; no push, PR or release is part of this delivery. That
restriction takes precedence over the saved queue's generic publishing workflow.

## Tested platform and commands

Ubuntu **26.10**, Linux **amd64**, kernel **7.3.0-11-generic**; Go **1.27.1**,
`GOAMD64=v1`, `CGO_ENABLED=0`, `GOFIPS140=off`. The installed Go distribution is
Ubuntu's `/usr/lib/go-1.27`; identical-toolchain reproducibility is the tested
claim, not equivalence between independently patched Go distributions.
Packaging tools: GNU tar **1.35**, gzip **1.14**. Python **3.14.8** performs the
outside-checkout check. Browser development tools: Node **24.23.0**, Playwright
**1.65.1**, headless Chromium **159.0.8154.6**. No other OS/architecture or
browser engine is claimed supported.

Clean-cache build (fresh empty module and compiler caches):

```sh
ldm_cache=$(mktemp -d)
GOMODCACHE="$ldm_cache/modules" GOCACHE="$ldm_cache/build" bash scripts/build.sh
```

The exact compile command, with environment normalized by the script:

```sh
GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOEXPERIMENT= GOFIPS140=off \
GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0 \
go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= \
  -o bin/ldm ./cmd/ldm
```

| Verification | Result |
| --- | --- |
| Clean-cache build/download | Passed; `go mod verify` passed; `go.mod`/`go.sum` unchanged; Dagre 1.1.8 bundle and both licence digests matched. |
| Reproducibility | Passed; rebuilt from a separate source copy without `.git`, using the populated module cache with `GOPROXY=off`. `cmp` found identical binary and archive bytes. Archive owner/mode/order/time and gzip header are normalized. |
| Pin guards | A changed `.go-version` and a modified Dagre bundle were each rejected in a disposable source copy. |
| Package extraction | Every file passed packaged `SHA256SUMS`; docs, Go licences, Dagre and Graphlib licences and provenance are present. |
| Outside checkout | `python3 scripts/verify-package.py bin/ldm` passed with only the copied executable present in its working directory. All 10 UI/vendor files and the root page matched source bytes; JS/CSS MIME types and a reference map matched expected output. SIGTERM and Ctrl-C exited successfully; the same port was reused. No runtime files appeared in that directory. |
| Runtime linkage | `file` reports a statically linked Linux x86-64 ELF. `readelf -l` has no INTERP or DYNAMIC program header. `go version -m` shows the five Linux runtime modules, CGO off and path trimming. |
| Module licence audit | All seven retained module licence texts matched their pinned downloaded module archives, including platform-specific shellescape/wincred. |
| Go checks | `go test -race ./...`, `go vet ./...`, formatting and `git diff --check` passed. Existing credential tests cover hidden terminal echo/restoration, set/replace/clear, tamper/missing keys, redaction and restart with synthetic credentials. |
| Browser checks | `go test -c -o bin/ldm-integration.test ./cmd/ldm`, `npm ci --prefix web/tests`, then `node --test web/tests/browser.test.cjs cmd/ldm/integration.browser.cjs`: **31/31 passed** against the packaged binary and synthetic integration harness. |
| Large fixture | Five runs of 500 selected issues / 2,000 edges passed the existing two-second layout target; worker layout 183.1–215.7 ms, snapshot to paint opportunity 244.3–300.6 ms. This is synthetic rendering, not live API latency. |

Sandboxed attempts initially lacked DNS/local-socket permission. Download and
loopback/browser checks then passed with the required host permissions; no code
change was needed to work around those environment limits. The private fake
D-Bus test remains conditional on `dbus-daemon`; it is absent here. The ordinary
real-keyring test is opt-in and was not rerun by I2.

Binary SHA-256:

```text
291c5d517aff4b78431b6e17e7396ae2d9a0d380e76dc801fde8fea66fa49a80
```

The final archive checksum and local source commit are recorded with the delivered
package. The archive includes `BUILDINFO.txt`, `SHA256SUMS`, pinned module inputs
and `ASSETS.sha256`; companion documents are not runtime inputs.

## Remaining limits

I1's **real Linux Secret Service smoke test passed**, but the provider brand was
not identified. I2 did not enter a real Linear key, query private Linear data,
deliberately lock the user's real keyring, or install/reconfigure a desktop
keyring. GNOME setup/unlock guidance is documented, not a newly tested desktop
installation. Live Linear counts, relation direction, permissions and loading
latency remain unverified. Complete the explicit
[I1 live checklist](i1-integration.md#exact-remaining-live-check-for-i2) through
`ldm auth set`'s hidden prompt; do not submit secrets or private issue payloads
as test evidence.

Firefox/WebKit, assistive technology and other operating systems remain untested.
One active map load is shared across tabs; another tab may cancel it. Preferences
are last-writer-wins across processes. No passphrase fallback, OAuth, multi-account
profiles, background sync, mutations or exports are included. A successful
package/fixture check is not a claim of live end-to-end acceptance.
