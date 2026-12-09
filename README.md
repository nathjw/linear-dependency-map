# Linear dependency map

One local Go executable for a read-only Linear dependency map. HTML, CSS,
plain JavaScript and pinned Dagre are embedded. No database, container service,
CDN or frontend runtime is needed to run it.

## Build and start

Target: **Linux amd64 desktop**, Go **1.27.1** for the Linux build. Live use requires a
user-session Secret Service login keyring and a Linear personal key with Read
permission. Other platforms have not been validated.

```sh
bash scripts/build.sh
./bin/ldm auth set             # Enter the key only at the hidden terminal prompt
./bin/ldm serve                # Opens http://127.0.0.1:8787
```

The build also produces `bin/ldm-linux-amd64.tar.gz` with guides, licences and
checksums. Windows users can build with PowerShell 5.1 or newer and Go 1.27.1
or a newer 1.27 patch release:

```powershell
.\scripts\build.ps1
.\bin\ldm.exe serve --fixture --no-open
```

This produces `bin/ldm.exe` and `bin/ldm-windows-amd64.zip`. See the
[Windows build instructions](docs/build.md#windows) for prerequisites and
validation limits. To try embedded demonstration data on Linux without a key:

```sh
./bin/ldm serve --fixture --no-open
```

Bare `--fixture` loads the fictional parcel tracking showcase, with branching
dependencies and mixed workflow states. Select **SHIP-104** and toggle **Focus
view** to compare active blockers with completed prerequisites. Use
`--fixture NAME` (for example `--fixture reference`) for another sample.

The CLI uses [Cobra](https://github.com/spf13/cobra), with help and examples for
every command:

```sh
ldm --help
ldm serve --help
ldm help auth set
ldm completion bash --help    # Setup instructions for your shell
```

Tab completion supports Bash, Zsh, Fish and PowerShell, including fixture names.
See [shell completion setup](docs/operator-guide.md#help-and-shell-completion).

Use `--port 8788` (or `-p 8788`) for another fixed port or `--port 0` for a free one. The
listener binds only IPv4 `127.0.0.1`. Ctrl-C/SIGTERM shuts it down.
Restart after `ldm auth set` or `ldm auth clear`; clear removes local credentials,
not the key in Linear. Credentials are AES-256-GCM encrypted in
`~/.ldm/credentials.enc`, with the encryption key in the OS keyring.

Choose Team → Project → Milestones, then **Load issues**. Type to filter the
project list; projects are grouped by status. Team and project both filter primary issues;
All (*) includes no-milestone issues. Arrows mean blocker → blocked issue.
Direct external neighbours are context. Stale/partial warnings remain visible.
Sidebar sections and visibility filters remember their state across browser reloads.

- [Operator guide: install, key setup, use, replacement and recovery](docs/operator-guide.md)
- [Reproducible build and development checks](docs/build.md)
- [Dependency provenance and licences](docs/third-party-notices.md)
- [I2 packaging evidence and limits](docs/i2-packaging.md)
- [I1 integration evidence and remaining live check](docs/i1-integration.md)
- [Frozen contracts](docs/contract.md), [fixtures](docs/fixtures.md), [ownership](docs/handoff.md)

I1 passed synthetic end-to-end checks and a real Linux keyring smoke test.
**Authenticated live Linear validation remains pending**; see the I1 checklist.
Demonstration mode never accesses credentials/preferences and is never an
automatic fallback from live mode. OAuth, environment-variable credentials,
browser credential entry, exports and background sync are outside this slice.
