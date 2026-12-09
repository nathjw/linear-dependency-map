# A1 credential and startup handoff

A1 consumes the integrated F0 commit `2feb390` and leaves `ldm.v1` /
`ldm.fixture.v1` unchanged. It owns the CLI, credential store, identity-only
Linear client and listener lifecycle. Full selectors/map loading belong to A2;
production graph assembly belongs to I1. Live mode currently exposes identity
and reports selector/map calls unavailable (503), never successful empty data.
Fixture mode still runs without reading the home directory or keyring.
Preferences in this intermediate assembly remain in memory; the future
`config.json` file is reserved and is explicitly preserved by credential clear.

## Commands

```sh
go build -trimpath -o bin/ldm ./cmd/ldm
./bin/ldm auth set
./bin/ldm serve                  # http://127.0.0.1:8787; opens browser
./bin/ldm serve --port 8788 --no-open
./bin/ldm auth clear
```

`auth set` requires an interactive terminal, disables echo, validates a read-only
identity query, then saves. Personal keys are sent directly in `Authorization`,
without `Bearer`, as required by [Linear's API documentation](https://linear.app/developers/graphql).
Keys cannot be supplied via arguments, pipes, environment variables, or browser
forms. Identity HTTP requests have a timeout, reject redirects and redact raw
HTTP/GraphQL errors. Invalid replacement keys leave the old credential intact.

`serve` loads the credential once, validates identity, binds TCP/IPv4 explicitly
to `127.0.0.1`, prints the actual URL, and attempts browser opening. `--port 0`
requests an ephemeral loopback port. An occupied fixed port is an error; there
is no alternate address/port fallback. Browser failure leaves the server running
with the printed URL. Ctrl-C/SIGTERM cancels requests and shuts down the listener.

Credential changes apply after restart. `auth clear` removes local ciphertext
and its keyring entry; it does **not** revoke the API key in Linear. Running
servers retain their loaded key until stopped. Non-secret preferences survive.

## Storage and recovery

- `~/.ldm` is mode `0700`; credential, temporary ciphertext and lock files are
  `0600` on Unix. Existing modes are tightened. Symlink/nonregular credential
  and lock files, and a symlink store directory, are refused.
- `credentials.enc` contains a JSON envelope with `version:1`,
  `cipher:"AES-256-GCM"`, base64 nonce and authenticated ciphertext. The version
  and cipher are bound through fixed associated data. Each write uses a fresh
  random 96-bit nonce. The 256-bit encryption key is generated with `crypto/rand`.
- The encryption key exists in the OS keyring under service `ldm`, account
  `credentials-v1-<SHA256 of absolute store path>`. Neither it nor the plaintext
  Linear key is written to the application directory. Moving the store to a
  different home path requires setup again or restoring the corresponding entry.
- A nonblocking OS file lock covers load/set/clear across processes. A conflicting
  operation receives a retry message. The empty lock file intentionally remains;
  OS locks release on process exit, so no stale PID cleanup is needed. Local
  filesystems with working advisory locks, atomic rename and fsync are required.
- The first set saves and reads back the keyring entry **before** committing the
  file. Replacements reuse that encryption key. The new ciphertext is written
  to a same-directory private temporary file, synced, closed, renamed, then the
  directory is synced. A failed/interrupted file write never deletes the key.
  Failure before rename preserves the old file; failure after rename can leave
  either committed value, both decryptable with the retained key. Retry is safe.
- An interrupted first set may leave an orphan keyring entry; another set reuses
  it. Clear removes ciphertext and interrupted ciphertext temp files, syncs that
  deletion, then deletes the keyring entry. An interrupted/failed keyring delete
  leaves an orphan entry and asks the user to retry clear. It cannot leave a
  persisted credential whose key was deleted before its file removal.
- A missing credential points to `ldm auth set`. A locked/denied keyring asks the
  user to unlock it; an unavailable keyring asks for the desktop Secret Service.
  A lost key or invalid authenticated ciphertext requires restoring a matching
  backup or an explicit `auth clear` followed by `auth set`. Set refuses implicit
  destructive recovery. Errors never include provider text, API responses or keys.

The OS adapter uses [go-keyring](https://github.com/zalando/go-keyring). Linux
requires a running user-session D-Bus Secret Service (for example GNOME Keyring)
with an accessible login collection. The adapter can present the provider's
unlock/permission prompt. There is no plaintext/passphrase fallback or OAuth.
Linux is this slice's acceptance platform; other desktops need their own smoke
checks before support is claimed.

The pinned provider does not support cancellation during an unlock prompt. Each
OS keyring call therefore runs in a short-lived subprocess of the same executable.
Ctrl-C, SIGTERM or context cancellation terminates the helper and waits for it to
exit before the store releases its lock. No abandoned provider goroutine can
resume a set/delete after another credential operation starts. Unix helpers use
a private process group so provider subprocesses are terminated together; Linux
also kills the helper if its parent dies. Requests and keys use private pipes,
never command arguments, environment variables or temporary files. As with any
interrupted write, cancellation can happen after a provider has already committed;
the existing orphan-key and clear-retry recovery rules still apply.

## Verification and I1 desktop check

Automated tests use temporary stores, fake keyrings, a fake Linear HTTP endpoint,
real loopback sockets, and a Linux pseudo-terminal. They cover set/load/replace/
clear, validation failure preservation, nonce changes, tampering, missing/wrong
keys, provider failure redaction, atomic-write failures before/after commit,
concurrent mutation refusal, process-exit lock release, private Unix permissions,
non-secret preference preservation, terminal echo/restoration, occupied/custom
ports, browser failure/no-open, and cancellation. Tests never require a real
Linear API key or write the user's application credential.

Keyring cancellation tests start blocked provider subprocesses for Get, Set and
Delete, then cancel after entry and verify process exit and store-lock reuse.
`TestOSKeyringCancelsUnansweredPrompt` additionally exercises the pinned provider
against a private fake Secret Service when `dbus-daemon` is installed. That test
is skipped in the A1 worker environment, where `dbus-daemon` is absent; the
deterministic subprocess and store-lock tests run without it.

```sh
go test -race -timeout=60s ./...
go vet ./...
go build -trimpath -o bin/ldm ./cmd/ldm
```

**Desktop keyring smoke result: pending user-environment check for I1.** No real
desktop keyring or Linear credential was accessed during A1's automated tests.
In the user's unlocked Linux desktop login session, run:

```sh
LDM_KEYRING_SMOKE=1 go test ./internal/credentials \
  -run '^TestOSKeyringSmoke$' -count=1 -timeout=30s
```

This opt-in test writes, reads, deletes and verifies removal of a random
32-byte disposable value under a unique `ldm-keyring-smoke` account. It does not
use the real `ldm` account or a Linear key. Record the provider and result in I1,
and check locked/unavailable-keyring guidance in that desktop environment. Then
exercise real `auth set` → `serve` → restart → clear, after A2/I1 integration.

Pinned dependencies and retained license texts are in `go.mod`, `go.sum` and
[third-party notices](third-party-notices.md).
