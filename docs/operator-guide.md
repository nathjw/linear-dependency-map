# ldm operator guide

`ldm` is one local Go executable with its HTML, CSS, JavaScript, Dagre layout
bundle and demonstration data embedded. It reads Linear; it never changes issues.
No database, container service, CDN, Node or frontend runtime is needed to run it.

## Install and set up

The supported first-slice target is **Linux amd64 in a desktop login session**.
The tested environment is Ubuntu 26.10; browser verification uses Chromium.
Other distributions, architectures, macOS and Windows have not been validated.
Live use needs HTTPS access to `api.linear.app`, the system CA certificates, a
browser, and an unlocked user-session D-Bus Secret Service login keyring. Local
storage must support file locks, atomic rename and fsync. `xdg-open` is optional
when using `--no-open`. See [build instructions](build.md) for supported Go versions.

From the source checkout:

```sh
bash scripts/build.sh
mkdir -p "$HOME/.local/bin"
install -m 755 bin/ldm "$HOME/.local/bin/ldm"
export PATH="$HOME/.local/bin:$PATH"
ldm help
```

Alternatively, extract the locally built `bin/ldm-linux-amd64.tar.gz`, enter its
`ldm-linux-amd64` directory, run `sha256sum -c SHA256SUMS`, then install `ldm`
from there. Keep the accompanying documentation and licence records. They are
not runtime inputs. Add `~/.local/bin` to your shell's PATH for future terminals,
or invoke `~/.local/bin/ldm` directly. Do not run the application with `sudo`.

In Linear, open **Settings → Account → Security & Access → Personal API keys**.
Create a key for this application with **Read** permission. Your workspace admin
must allow member API keys. If restricting teams, include the selected teams and
any teams whose direct blockers/unblocked issues you need to see; the key never
grants access beyond your account. These controls are described in
[Linear's API key documentation](https://linear.app/docs/api-and-webhooks)
(checked 9 December 2026).

In your desktop terminal:

```sh
ldm auth set
ldm serve
```

Enter the key **only at the hidden `Linear API key (hidden):` prompt** and press
Enter. Nothing is echoed. Setup validates identity before saving. Pipes,
command-line keys, environment-variable setup and browser credential entry are
unsupported. Never paste a key into chat, examples or logs. The decrypted key
stays in Go and is absent from browser payloads and application error bodies.

`serve` validates the saved key, prints **http://127.0.0.1:8787**, and opens a
browser. The server runs in the foreground until you stop it:

```sh
ldm serve --port 8788 --no-open
ldm serve --port 0 --no-open
```

`--no-open` leaves navigation to you; use the printed URL. `--port 0` asks the OS
for a free port. A busy fixed port fails instead of silently choosing another.
All ports bind explicitly to IPv4 **127.0.0.1**, never LAN/wildcard addresses.
Browser-launch failure leaves the server running. Ctrl-C or SIGTERM cancels
in-flight work and closes the listener (up to five seconds to drain requests).
Closing the browser tab alone does not stop the server.

## Help and shell completion

Run `ldm` or `ldm --help` for a quick start and command list. Each command has
focused help, defaults and examples: `ldm serve --help`, `ldm auth set --help`,
and `ldm help auth clear`. Running `ldm auth` shows credential guidance.
`-h` is shorthand for `--help`; `-p` is shorthand for `serve --port`.
Unknown commands suggest nearby command names, and invalid options point to the
relevant help. Errors omit supplied arguments so an accidentally pasted key
is not echoed.

Generate shell completion with `ldm completion bash`, `zsh`, `fish` or
`powershell`. Completion covers commands, options and embedded fixture names;
it does not access your credentials or contact Linear.

For the current shell session:

```sh
# Bash (requires bash-completion)
source <(ldm completion bash)

# Zsh
autoload -U compinit; compinit
source <(ldm completion zsh)

# Fish
ldm completion fish | source
```

```powershell
ldm completion powershell | Out-String | Invoke-Expression
```

Use `ldm completion <shell> --help` for persistent setup instructions.
Then try `ldm serve --fixture <Tab>` to explore the available demonstration data.

## Read the map

Choose **Team → Project → Milestones**, then **Load issues**. Type to filter
projects, grouped by their Linear status. Milestones follow their Linear order
and stack in columns. Filters collapse after loading; **Change filters** opens
them again and **Hide filters** collapses them manually. Primary issues must match the team
**AND** project **AND** milestone scope, even in projects shared across teams.

| Milestone choice | Included primary issues |
| --- | --- |
| All (*) | Every non-archived issue in that team/project, including no milestone. |
| One or more named milestones | Issues in any selected milestone (OR). |
| No milestone | Issues with no milestone; combine with named milestones to include both. |
| Nothing selected | No query; choose a scope. |

Completed, cancelled and isolated issues stay in scope; archived primary issues
do not. Direct incoming/outgoing neighbours outside the scope are labelled
**context**, including archived neighbours when accessible. They do not count
toward selection totals and are not expanded recursively. Known unreadable
endpoints are labelled unavailable; completely undisclosed resources cannot be
inferred. Completeness is always relative to your API visibility.

External context (including unavailable endpoints) and cancelled/duplicate issues
are hidden by default. Use **Show external context** and **Show cancelled and
duplicate** above the map to display them. These two choices are remembered in
this browser for the local server address, including its port. Search and the
milestone key include only displayed issues. Hiding issues does not change
readiness or dependency analysis; hidden prerequisites still appear in details,
labelled as hidden, so blockers are not mistaken for missing dependencies.

Arrows mean **prerequisite → dependent**. Click/Enter selects an issue in
the right sidebar and highlights its unfinished upstream prerequisites in red,
including prerequisites of prerequisites. Direct dependents stay blue.
**Focus view** fades unrelated issues and completed prerequisite cards. Bold
dashed arrows mark completed links in the upstream chain. If you select a
completed issue, the same arrows point to its direct dependents.
Selecting a card keeps the map position, zoom and other cards unchanged. An 8px left stripe
summarises issue state; the **Workflow**
and **Dependencies** fields show the raw workflow name and dependency evidence
independently. Blue active/review cards can still have amber **Blocked · N** locks.
Green means queued work with clear dependencies in complete analysis, without
promising priority or scheduling. Unknown and external issues never become Ready;
external cards show **Not assessed**. Partial analysis retains known blocker
counts and an incomplete-data label. A small named footer marker identifies the
milestone. Icons and labels distinguish states without colour.

The sidebar has three collapsible sections: **Selected issue details**,
**Status colours** (the card and connector key), and **Milestones** (only those
shown on the map). Collapsing issue details also clears the selected card;
selecting a card opens its details again.
Escape clears the pinned selection. Search matches identifier/title; pan, zoom
and Fit navigate the map. Actual Linear status names remain visible. A completed
blocker clears its edge; cancelled, unknown or unreadable blockers require
attention. Missing dependency evidence prevents a confident startable label.

Cycles remain visible with pink connectors and numbered card labels, preserving
the original direction of arrows.

**Load issues** applies your finished milestone selection. Complete milestone
snapshots are cached in memory for the current team/project; adding milestones
loads only those not yet cached, and removing or restoring cached milestones
needs no server request. Cycles and readiness are recalculated
for the selected scope. **Refresh** discards that cache and fetches the current
selection again. Changing team/project or reloading the page clears the client
cache. Hover over **Refresh** for fetch timestamps and check visible warnings: a failed refresh may retain a **stale** snapshot with its original
time; **partial** means detected missing data, even if some cards look complete.
Loading and completion icons appear beside **Refresh**; their tooltips and
screen-reader announcements describe the current status. Sidebar sections remember
their expanded/collapsed state across browser reloads when browser storage is available.
Retry Refresh after restoring connectivity/access. Initial failures have no old
map to show; authentication rejection requires credential repair. There is no
background sync. Use one tab for loading: another tab can cancel active work.

## Storage, replacement and removal

`~/.ldm/credentials.enc` stores a versioned AES-256-GCM encrypted envelope with
a fresh nonce per write. The random 256-bit encryption key lives separately in
your OS keyring (service `ldm`, account derived from the absolute storage path).
The directory is private (`0700`); credential files are `0600` on Linux.
`~/.ldm/config.json` remembers non-secret selection/review preferences.
An encrypted file alone is not a restorable credential without its matching
keyring entry. Moving to another home path normally requires setup again.

To replace a Linear key, stop `serve` with Ctrl-C, run `ldm auth set` again, enter
the new key at the hidden prompt, then run `ldm serve`. Failed validation preserves
the old saved credential. File replacement is atomic; after a disk-write error,
check permissions/free space and retry. Replacing the binary follows the same
stop → install → start sequence; existing credentials/preferences remain.

To remove local credentials, stop every running server, then run:

```sh
ldm auth clear
```

Clear removes ciphertext and its encryption key; preferences and the empty lock
file remain. If it reports a remaining keyring entry, unlock/fix the provider and
retry clear. **Clearing does not revoke the key in Linear**; revoke it separately
in Linear settings if desired. Any already-running server retains its loaded
key until stopped. Setting, replacing or clearing credentials always requires a
server restart. Restart also clears in-memory graph caches.

## Linux keyring and recovery

Use the same desktop user/session for setup and serving. The pinned adapter
requires a Secret Service **login collection**; GNOME Keyring is one provider.
On an Ubuntu desktop without one, install `gnome-keyring` and the `seahorse`
Passwords and Keys utility through the distribution package manager, then log
out and back in to initialize the normal desktop session. Confirm a Login
keyring exists and is unlocked. Package installation and a newly configured
desktop were not exercised by I2. See the
[pinned adapter prerequisites](https://github.com/zalando/go-keyring/tree/v0.2.6#dependencies).

In **Passwords and Keys**, select Login under Passwords, use Unlock (or its
closed-lock icon), and enter the keyring password in the desktop dialog.
[GNOME's unlock instructions](https://teams.pages.gitlab.gnome.org/websites/help.gnome.org/seahorse/keyring-unlock.html)
describe the procedure. Automatic/fingerprint login may leave it locked; unlock
manually. If your login password changed, the keyring may still require the old
password. Do not delete the whole desktop keyring to repair this application's
credential. A provider permission/unlock prompt may appear during `ldm` commands;
Ctrl-C cancels the command if it cannot be completed.

| Symptom | Action |
| --- | --- |
| No saved credential | Run `ldm auth set` in an interactive desktop terminal. |
| Locked/access denied | Unlock Login in Passwords and Keys, allow the provider prompt, retry. |
| Keyring unavailable | Return to your normal logged-in desktop terminal and confirm its Secret Service is running. A root, SSH, headless or isolated D-Bus session may not have that collection. There is no passphrase/plaintext fallback. |
| Missing encryption key or corrupt credential | Restore the matching ciphertext/keyring backup, or explicitly run `ldm auth clear`, then `ldm auth set`, then `ldm serve`. Set intentionally refuses to overwrite an unreadable old credential. |
| Clear removed ciphertext but keyring cleanup failed | Fix/unlock the provider and rerun `ldm auth clear` before setup. |
| Cannot access storage/write failed | Check ownership, private permissions and free space in `~/.ldm`; symlinks/nonregular credential or lock files are refused. Do not remove the whole directory or unrelated keyring entries. |
| Another credential operation is running | Finish/cancel it and retry; the OS releases its lock on exit. Do not delete the lock file. |
| API rejects key or scope is missing | Check revocation, Read permission, team access and account visibility in Linear; replace via the hidden prompt and restart. For rate limits/network failures, wait and retry Refresh. |
| Port occupied / no browser opens | Choose another `--port` or `--port 0`; open the printed URL manually. |

For an offline installation check, run
`ldm serve --fixture --no-open` for the fictional parcel tracking showcase
(or `--fixture NAME` for another example). This uses embedded demonstration data,
touches neither credentials nor persisted preferences, and makes no Linear calls.
`ldm help` lists other fixtures. It is not evidence of a working live key.

I1 passed a real Linux keyring smoke check and synthetic end-to-end tests.
**Live Linear counts, blocker direction, permissions and latency remain
unvalidated** until the user performs the [remaining live check](i1-integration.md#exact-remaining-live-check-for-i2).
See [I2 evidence](i2-packaging.md). OAuth, profiles, mutations, exports and a
background service are outside this slice.
