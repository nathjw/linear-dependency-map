# Linear dependency map

<p>
  <a href="docs/screenshots/map-overview.png"><img src="docs/screenshots/map-overview.png" width="32%" alt="Full dependency map" /></a>
  <a href="docs/screenshots/focus-view.png"><img src="docs/screenshots/focus-view.png" width="32%" alt="Focus view highlighting prerequisites and dependents" /></a>
  <a href="docs/screenshots/issue-details.png"><img src="docs/screenshots/issue-details.png" width="32%" alt="Selected issue and its dependencies in the full map" /></a>
</p>

A local, read-only app that turns your Linear issues into an interactive dependency
map. See what blocks each issue, trace dependencies, and spot cycles. It runs as
one Go executable and opens in your browser.

## Run

Install **Go 1.27.1 or a newer 1.27 patch release**, then run these commands from
the source checkout. For live data, use a Linear personal API key with **Read**
permission; `auth set` prompts for it. Linux also needs an unlocked desktop keyring.

**Linux**

```sh
bash scripts/build.sh
./bin/ldm auth set
./bin/ldm serve
```

**Windows (PowerShell 5.1+)**

```powershell
.\scripts\build.ps1
.\bin\ldm.exe auth set
.\bin\ldm.exe serve
```

To try the demo without an API key, skip `auth set` and add `--fixture`
to the `serve` command. The app opens at **http://127.0.0.1:8787**; press **Ctrl-C**
in the terminal to stop it.

[Setup and usage](docs/operator-guide.md) ·
[Build details and platform support](docs/build.md) ·
[Licences](docs/third-party-notices.md)
