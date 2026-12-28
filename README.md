# Elixir MCP Collector

**What this is:** the operator-run worker for
[Elixir MCP](https://elixir.poapkings.com), a service that records
Clash Royale history and serves it to AI agents. Clash Royale's own API
only returns the present moment; Elixir MCP keeps the history — and this
small program is how the data gets fetched.

**Why it exists:** the Clash Royale API only accepts requests from
allowlisted IP addresses, so fetching has to happen on machines with
stable IPs that volunteers run. A collector leases a work item ("fetch
this player", "fetch this clan's war") from Elixir MCP over HTTPS,
calls the Clash Royale API with the operator's own key, and posts the
result back. It never chooses its own targets and never sees any user's
private data — only public game data.

**Zero trust by design.** A collector holds exactly two secrets: your
Clash Royale API key and a bearer token Elixir MCP issues you. Its only
way into Elixir MCP is **three HTTPS endpoints** (config, lease,
submit) — no AWS credentials, no database, no cloud access of any
kind. The Go binary has no third-party dependencies at all: it is the Go standard library and nothing else. Elixir MCP tells the running
collector what to fetch (it even computes the exact API path), so the
service can change what it collects without you ever updating anything.
More collectors mean resilience, never a bigger rate budget: the whole
fleet shares one global ~1 request/second budget by design (that is
Supercell Terms-of-Service posture, not a limitation to work around).

Running a collector earns its operator a higher daily tool-call quota
on Elixir MCP, a Clash Royale card as its public identity, and a spot
on the collector ladder.

## You need

- A machine that stays on, with a **static public IP** (this is the
  real requirement — Clash Royale keys are IP-allowlisted).
- A **Clash Royale API key** from <https://developer.clashroyale.com>,
  created with that IP allowlisted.
- Nothing else: the collector is a single self-contained binary.

## 1. Raise your hand

At <https://elixir.poapkings.com> → **Account → Collector**, pick a
short machine name and raise your hand. Elixir MCP assigns your
collector a Clash Royale **card identity** (its public name). When the
maintainer approves and provisions it, that same page shows your
**collector token once** — copy it. It looks like `emcg_…`.

There is no IP to submit, no account to create on our side, no
credentials handed over out of band. Just the token you copy.

## 2. Configure

Copy `.env.example` to `.env` (mode `600`) next to where the collector
will run, and fill in the two secrets:

```sh
CR_API_TOKEN=your-clash-royale-key
ELIXIR_API_TOKEN=emcg_your-collector-token
```

That is the entire configuration. Everything else — how fast to fetch,
what to fetch, when to back off — the server hands the collector at
startup.

**Where `.env` goes:** the collector reads it from **its own
directory** — beside the binary — not from wherever you happen to be
standing. Set `ELIXIR_MCP_ENV_FILE` to an absolute path if you would
rather keep config somewhere else.

**Keep it private.** `.env` holds both secrets, so it should be readable
by its owner only. If it is readable by group or other accounts, the
collector tightens it to owner-only at startup and logs a warning; when
it cannot (the file belongs to another account, or sits on a read-only
filesystem) it logs that, keeps running, and `collector doctor` shows
the finding. `install.sh` does the same repair, and `install.ps1` sets
a Windows ACL that lets only your account (and SYSTEM) read the file.

**Only over HTTPS.** Your collector token goes with every call, so the
collector talks to Elixir MCP over HTTPS only. Nobody normally sets
`ELIXIR_API_BASE`. If it is set to a plain `http://` address, the
collector switches it to `https://` and logs a warning. The one
exception is a loopback address (`localhost`, `127.0.0.1`, `::1`) for
local development, which stays on plain HTTP with a note. The collector
also refuses to follow a redirect from HTTPS down to HTTP.

## 3. Run it

**Nowhere to run it yet?** [`docs/recipes/`](docs/recipes/README.md)
has a decision table and a one-paste cloud-init file: an Oracle Always
Free VM with a reserved IP costs nothing and comes up collecting from
the create-instance form. Recipes for Hetzner, Synology, macOS and
Windows are there too, and a template for adding yours.

Runs the same on **macOS, Windows, and Linux** — a prebuilt binary
exists for each (Apple Silicon and Intel Macs; Windows x64 and ARM;
Linux x64, ARM64, and ARMv7). Pick your platform below. Each installer
downloads the right binary, verifies its SHA-256, and registers a
service that keeps the collector running and restarts it after a
self-update. Run the commands from the directory holding your `.env`.

**Check the installer before you run it.** Every release is signed. The
commands below download the installer from the current release (the
one Elixir MCP has named) together with the release's `SHA256SUMS` and
its signature. They check the signature against the release key below
and the installer against `SHA256SUMS`, and only then run it. The
installer is pinned to its own release: it installs that release's
binary and checks it against the checksums built into it, so nothing it
downloads afterwards needs trusting. The key is also in
[`SECURITY.md`](SECURITY.md), which explains it.

```
elixir-mcp-collector-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFvN1mZGTcFXSGnIXf8h33cxAhvrHPYn80BO5FkELh28
```

The signature check needs OpenSSH 8.1 or newer (`ssh-keygen`), which
macOS 11+, current Linux distributions and DSM 7 have. Nothing runs
unless every check passes.

### macOS

```sh
base=https://github.com/jthingelstad/elixir-mcp-collector/releases/latest/download
curl -fsSL -O "$base/install.sh" -O "$base/SHA256SUMS" -O "$base/SHA256SUMS.sig" &&
echo 'elixir-mcp-collector-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFvN1mZGTcFXSGnIXf8h33cxAhvrHPYn80BO5FkELh28' > allowed_signers &&
ssh-keygen -Y verify -f allowed_signers -I elixir-mcp-collector-release \
  -n elixir-mcp-collector-release -s SHA256SUMS.sig < SHA256SUMS &&
grep ' install.sh$' SHA256SUMS | shasum -a 256 -c - &&
sh install.sh
```

Installs a launchd agent. Logs: `~/Library/Logs/elixir-mcp-collector.log`.

### Windows

In PowerShell (Windows 10 1809+ has `ssh-keygen`; if yours does not,
add the optional feature **OpenSSH Client**). The whole block runs as
one, so a failed check stops it:

```powershell
& {
  $ErrorActionPreference = "Stop"
  $base = "https://github.com/jthingelstad/elixir-mcp-collector/releases/latest/download"
  foreach ($f in "install.ps1", "SHA256SUMS", "SHA256SUMS.sig") { Invoke-WebRequest "$base/$f" -OutFile $f }
  Set-Content allowed_signers 'elixir-mcp-collector-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFvN1mZGTcFXSGnIXf8h33cxAhvrHPYn80BO5FkELh28' -Encoding ascii
  cmd /c "ssh-keygen -Y verify -f allowed_signers -I elixir-mcp-collector-release -n elixir-mcp-collector-release -s SHA256SUMS.sig < SHA256SUMS"
  if ($LASTEXITCODE -ne 0) { throw "SHA256SUMS is not signed by the release key - not installing" }
  $want = @(Select-String -Path SHA256SUMS -Pattern ' install\.ps1$')
  if ($want.Count -ne 1 -or (Get-FileHash install.ps1).Hash.ToLower() -ne $want[0].Line.Split(' ')[0]) {
    throw "install.ps1 does not match the signed SHA256SUMS - not installing"
  }
  powershell -NoProfile -ExecutionPolicy Bypass -File install.ps1
}
```

Installs a Scheduled Task (built into Windows — nothing else to
install) that starts at logon and starts the collector again whenever
it exits.

### Linux

```sh
base=https://github.com/jthingelstad/elixir-mcp-collector/releases/latest/download
curl -fsSL -O "$base/install.sh" -O "$base/SHA256SUMS" -O "$base/SHA256SUMS.sig" &&
echo 'elixir-mcp-collector-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFvN1mZGTcFXSGnIXf8h33cxAhvrHPYn80BO5FkELh28' > allowed_signers &&
ssh-keygen -Y verify -f allowed_signers -I elixir-mcp-collector-release \
  -n elixir-mcp-collector-release -s SHA256SUMS.sig < SHA256SUMS &&
grep ' install.sh$' SHA256SUMS | sha256sum -c - &&
sh install.sh
```

Downloads the binary; then supervise it with systemd — edit `User=`
and the three `/CHANGE_ME` paths (`WorkingDirectory=`, `ExecStart=`,
`ReadWritePaths=`) in `scripts/elixir-collector.service`, copy it to
`/etc/systemd/system/`, and `sudo systemctl enable --now
elixir-collector`. Running several collectors, one directory each? The
unit's header shows the `elixir-collector@.service` form with `%i`.

The unit is sandboxed: no capabilities, no privilege escalation, a
private `/tmp`, the kernel and devices hidden, and the whole filesystem
read-only except the collector's own directory. That directory has to be
in `ReadWritePaths=`, because self-update writes the new binary there. A
unit you installed before this was added keeps working as it is; copy
the new one over it (keeping your paths) and `sudo systemctl
daemon-reload` to pick up the sandbox.

### NAS and anything without systemd (Synology DSM, BSD, OpenWrt)

`scripts/run-forever.sh` is a plain KeepAlive loop: it runs the
collector, and restarts it whenever it exits (a crash, a self-update,
or its progress watchdog firing). Plain POSIX shell, so BusyBox `sh` on
DSM runs it as-is.

**Put it wherever the collector is.** The script searches its own
directory, its parent, and the current working directory, and runs the
first `collector` it finds — so the flat layout the installer produces
(`collector`, `.env` and `run-forever.sh` all in one folder) works
exactly as well as a git checkout with the script in `scripts/`. With
no binary in any of those places it prints what it looked for and
exits, rather than restart-looping in silence.

On Synology DSM, start over SSH by making a folder you own. A DSM share
is not writable by your user by default, so this takes `sudo`:

```sh
sudo mkdir -p /volume1/elixir-collector
sudo chown "$USER" /volume1/elixir-collector
cd /volume1/elixir-collector
```

Write your `.env` there first, because the installer looks for it in the
current directory and stops if it is missing:

```sh
printf 'CR_API_TOKEN=%s\nELIXIR_API_TOKEN=%s\n' "your-cr-key" "emcg_your-token" > .env
chmod 600 .env
```

Then pull the installer and the supervisor into the same folder, check
both against the signed `SHA256SUMS`, and run the installer (the Linux
commands above, with `run-forever.sh` added):

```sh
base=https://github.com/jthingelstad/elixir-mcp-collector/releases/latest/download
curl -fsSL -O "$base/install.sh" -O "$base/run-forever.sh" -O "$base/SHA256SUMS" -O "$base/SHA256SUMS.sig" &&
echo 'elixir-mcp-collector-release ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFvN1mZGTcFXSGnIXf8h33cxAhvrHPYn80BO5FkELh28' > allowed_signers &&
ssh-keygen -Y verify -f allowed_signers -I elixir-mcp-collector-release \
  -n elixir-mcp-collector-release -s SHA256SUMS.sig < SHA256SUMS &&
grep -E ' (install|run-forever)\.sh$' SHA256SUMS | sha256sum -c - &&
sh install.sh
```

Off macOS the installer starts nothing: it leaves the binary in place
and prints how to supervise it, and on DSM, which has no systemd for
you to use, that is `run-forever.sh`. Check what the supervisor
resolves before you wire it to boot:

```sh
sh run-forever.sh --check
```

That prints the binary it found and the log it will write, and exits
without running anything. Then add a **triggered task** in Control Panel
→ Task Scheduler → Create → Triggered Task → User-defined script, event
**Boot**, running as your own user, with this command:

```sh
cd /volume1/elixir-collector && sh run-forever.sh
```

**Always invoke it as `sh run-forever.sh`, never `./run-forever.sh`.** A
file fetched with `curl` carries no executable bit, and a boot task that
dies on permission denied tells you nothing.

The log lands next to the binary — `/volume1/elixir-collector/collector.log`
— unless you pass a path of your own as the one argument
(`sh run-forever.sh /volume1/logs/collector.log`). Start-up failures go
to both stderr and that log, so a boot task that dies at the pre-flight
check still leaves you something to read. The log rotates at 10 MB,
keeping one previous generation as `collector.log.1`; set
`MAX_LOG_BYTES` to change the threshold, or to `0` to turn rotation off.

### An unlisted platform?

Build the binary yourself: `go build -o collector ./cmd/collector` works
for any target Go supports. A self-built binary reports its version as
`dev` and never self-updates, so update it yourself when asked.

**Ran the Python collector?** It was retired on 2026-09-26. Stop it and
whatever supervises it, then run your platform's installer command
above (`install.sh`, or `install.ps1` on Windows) from the directory
holding its `.env` to put the Go binary on the same token.

## 4. Confirm it's working

**Ask the doctor first.** The collector carries a read-only preflight
that runs five checks and prints one summary — your runtime,
the `.env` and the shape of both secrets (never their values), what
Elixir MCP thinks this collector is (identity, lifecycle state, channel,
clock skew), the public IP your box reaches out from, and one cheap
Clash Royale read from that IP with your key:

```sh
./collector doctor
```

The two things that fail most, in words rather than status codes:

```
✓ elixir        https://elixir.poapkings.com/api/collector
  identity     Goblin Barrel (oracle-1)
  state        pending - installed, not yet promoted - the maintainer
               moves this collector to probation; nothing to fix here
```

```
✗ clash_royale  Clash Royale API rejected this key (403 accessDenied.invalidIp)
  Invalid authorization: API key does not allow access from IP 132.145.0.9
  your egress IP: 132.145.0.9
  fix: add 132.145.0.9 to this key's allowed IPs at developer.clashroyale.com
```

Exit code `0` is healthy, `1` means something on this box or its network
is broken, `2` means everything here is right and the collector is
simply not active yet (`pending`, `draining`). `--json` gives the same
report as a document to paste into an issue. Doctor never leases work, so
it is safe to run beside a live collector.

Once it is running, the collector writes JSON log lines to standard output; the installer
routes them to a file (`~/Library/Logs/elixir-mcp-collector.log` on
macOS; wherever your supervisor captures stdout on Windows/Linux).
Within a few minutes you'll see a startup line, a `config` line showing
your channel, then an **activity summary every 5 minutes** — jobs done,
fetch errors, channel. Warnings cover rate-limit backoff and refused
leases; if the collector can't reach the service for 5 minutes it logs
an error and exits so the supervisor restarts it clean.

Your collector's public status (by card name, heartbeat, and hourly
fetch rate) also shows on <https://elixir.poapkings.com/data/status>.

## Lifecycle

`pending` (your token already works: `/config` and the doctor answer,
but no work is leased yet) → the maintainer promotes it to `probation`
(it does real work immediately) → after a few clean days, `active`.
`draining` means no new work (planned retirement or a tripped safety
breaker); `revoked` means the token no longer works. Revoking is instant and is
the only thing needed to remove a collector — there is no cloud account
to tear down.

## Staying current

Released binaries self-update, always and automatically. Locally-built
binaries cannot, so their operators are expected to update them when
asked.

**Which release is live.** Every green build publishes a release, so a
release existing does not mean anyone runs it. Candidates are marked as
prereleases; the one Elixir MCP has named is promoted to **Latest**.
That is the release the installers download and the one collectors
update themselves to, so a fresh install always matches the fleet.

**When it checks.** At startup, then once an hour, as part of the same
`/config` call it already makes. There is no separate update poll and
no push: a fleet-wide rollout therefore lands within an hour of the
server naming a version, not instantly and not in days.

**What it trusts.** The `/config` response names a version, a SHA-256,
and a download URL for your exact platform. It never asks GitHub what
the newest release is, so the server is the only authority, and it
names one build per platform. The collector installs that build only if
all of these hold, and it checks every one before it runs anything it
downloaded:

- the URL is this repository's own release asset for exactly that
  version and platform (`github.com/jthingelstad/elixir-mcp-collector/releases/download/…`),
  and any redirect goes only to GitHub's download hosts;
- the release's `SHA256SUMS` is **signed** by the release key built
  into the collector, and lists both the SHA-256 the server named and
  that version;
- the download matches that SHA-256;
- the version is not below the oldest release the collector will ever
  install (the floor in `internal/v2/trust.go`).

So a compromised release page cannot push code to operators, because it
cannot sign. A compromised server cannot either: it can only choose
among releases this repository published and signed. A release that
fails a check is refused with a `self-update REFUSED` error in the log,
and the collector keeps running the version it has. [`SECURITY.md`](SECURITY.md)
has the details and the key.

**What it needs to reach.** Three hosts, all HTTPS on 443. If your NAS
or firewall allowlists egress, these are the entries:

| Host | Why |
|---|---|
| `elixir.poapkings.com` | lease, submit, config |
| `api.clashroyale.com` | the fetches themselves |
| `github.com` | the new binary, its `SHA256SUMS` and signature, from this repository's releases |
| `objects.githubusercontent.com`, `release-assets.githubusercontent.com` | where GitHub redirects those downloads |

**What it tells Elixir MCP about itself.** Every request to Elixir MCP
(config, lease, submit, and doctor's config read) carries the bearer
token and three headers describing the build, none of them secret:

| Header | What it is |
|---|---|
| `x-collector-version` | the version the binary was built as (`dev` for a local build) |
| `x-collector-binary-sha256` | the SHA-256 of the running binary, computed once at startup |
| `x-collector-release-key` | the `SHA256:` fingerprint of the release key built in (two, comma-separated, during a key rotation) |

The key fingerprint alone proves nothing, since the key is in the
source and any build carries it. What lets Elixir MCP show that a
collector runs a signed release is the binary's hash matching the
signed hash it holds for that version and platform. Local builds send
all three too; Elixir MCP decides what they mean. This is what the
collector says about itself, not an attestation
([`docs/THREAT-MODEL.md`](docs/THREAT-MODEL.md)).

**When Elixir MCP refuses it as too old.** Below the minimum version
Elixir MCP accepts, lease and submit answer HTTP 426
`client_too_old`, while config still answers, because config is how a
stale collector updates. The collector logs one error naming its
version, the minimum and Elixir MCP's hint, then re-reads config at
once and installs the release it names:

```
{"level":"error","msg":"the hub refuses this collector as too old (HTTP 426 client_too_old on lease): version v3.0.1, min_client_version v3.0.7 - …; re-reading /config to self-update"}
```

It keeps checking in at the normal interval, re-reads config every 5
minutes while the refusal lasts, and logs the error again only if a
new refusal starts. A local build cannot self-update, so its error says
to rebuild from a current checkout.

**What it looks like in the log.** An update is not a mystery exit. You
see the collector name it, then hand off to your supervisor:

```
{"level":"info","msg":"update authority names v2.0.52; self-updating"}
{"level":"info","msg":"v2.0.52 is signed by release key SHA256:… and its signed SHA256SUMS covers the hash the hub named"}
{"level":"info","msg":"updated; exiting for supervisor restart"}
```

Then `run-forever: worker exited (0); restarting in 2s`, and a fresh
startup line on the new version. An exit with no `updated` line above it
is a crash or the watchdog, not an update. A failed update logs
`self-update failed:` (a download that broke) or `self-update REFUSED`
(a release that did not prove itself) and keeps collecting on the old
binary — an update failure never stops collection, and the next hourly
check tries again.

**What version am I running?** Every startup logs it, so the newest such
line in your log is the answer:

```
{"level":"info","msg":"gateway up (go, zero-trust v2) version=v3.0.4"}
```

Versions are `v3.0.x`. Each release is the next patch, and a higher
number is always newer. The major moved from 2 to 3 on 2026-09-26 for
the Go-only collector with an updater that rolls itself back and
releases that are signed and verified before they run. The contract
with Elixir MCP is unchanged, and every `v3` is newer than every `v2`.

The collector also sends that version to the server on every call, so
the maintainer can see your version even when you cannot.

**How it writes the new binary.** The release's signature is checked
first, then the download against the SHA-256. It is then written to a new file with a random name in
the collector's own directory, created fresh so it can never follow a
link someone left there, and flushed to disk. Before anything else
changes, the collector **runs that file once** with `collector version`
and requires it to report the version the server named. That run reads
no `.env`, gets neither token and touches no network. A binary built
for the wrong CPU, or one that crashes on start, fails here, and the
old binary keeps running. Only then is the new file renamed over the
old binary in one step. If anything fails along the way, the temporary
file is removed and the old binary keeps running.

**If a new version cannot start, it rolls itself back.** The binary it
replaced is kept beside it as `collector.prev` until the new one gets
its first answer from Elixir MCP. Any answer counts, even an error;
then `collector.prev` is deleted, so a small disk never holds two
binaries for long. Until that answer:

- A start that dies without a clean exit (a crash, a kill, a power
  cut) is counted. After three, the collector puts `collector.prev`
  back and exits, and your supervisor starts the previous version.
- **An outage is not a crash.** If Elixir MCP or your network is down
  right after an update, the new version exits cleanly, restarts and
  tries again, as many times as it takes. That never counts toward a
  rollback.
- **After a rollback the collector refuses exactly the version that
  failed** on your machine, so it does not reinstall it and loop. It
  says so in the log at every hourly check. The refusal ends by itself
  the moment Elixir MCP names any other version. It is not a pin: you
  cannot set it, and it can only hold back a version the server named
  that then failed here. Deleting `collector.refused` retries that
  version.

```
{"level":"info","msg":"update trial: running v2.0.52; v2.0.51 is kept until the hub answers"}
{"level":"info","msg":"update to v2.0.52 proven (the hub answered); removed collector.prev"}
```

and, if it goes wrong:

```
{"level":"error","msg":"ROLLED BACK: v2.0.52 crashed 3 times before any answer from the hub; restored v2.0.51. ..."}
{"level":"error","msg":"REFUSING update to v2.0.52: it crashed before reaching the hub on this machine and was rolled back. ..."}
```

Files you may briefly see beside the binary: `collector.prev` and
`collector.trial` during an update's first minutes, and
`collector.refused` after a rollback. Leave them be.

**On Windows**, a running `.exe` cannot be overwritten, so the update
renames the old binary to `collector.exe.prev` beside itself and moves
the new one into its place. A rollback parks the failed one as
`collector.exe.failed`, deleted at the next start. Those two renames
are a moment apart. If the machine loses power between them,
`run-collector.cmd` (written by `install.ps1`) puts `collector.exe.prev`
back before it starts the collector. It also starts the collector
again after an update. Installs from before 2026-12-27 should re-run
`install.ps1`: without the new `run-collector.cmd`, an update leaves the
collector stopped until the next logon.

**Can I pin or opt out? No.** There is no pin, no flag to choose a
version, and no opt-out (`collector version` only prints the version
you have). A released binary runs the version the server names, and that
is deliberate: the fleet shares one global rate budget and one API
contract, so a collector running last month's code is a liability to
everyone else, not a private choice. If you cannot accept automatic
updates, running a collector is not for you.

A self-built binary is not a way around this. It is for developing on
this repo and for platforms with no prebuilt binary, and its operator
is expected to update it when asked.

## What a collector can and cannot do

- It fetches only the `(endpoint, entity_key)` pairs the server leases
  it; targets are chosen and prioritized by Elixir MCP.
- Its identity is stamped from its token server-side, so it cannot act
  as another collector.
- It paces itself (server-configured, ~1.5 s floor) and opens a circuit
  breaker on repeated 403s rather than hammering the API; it honors
  `Retry-After` on 429s (five minutes at most), taking no new work
  until the hold is over.
- It judges the transport overflow limit on the gzip+base64 size it
  actually sends (raw battlelogs well above 250 KB routinely fit once
  compressed); a genuine overflow is submitted as a structured error and
  counted as a lost fetch in the activity summary.
- On a transport failure or server 5xx while submitting, it retries the
  same lease within the server-supplied retry budget, which stays inside
  the lease's 90-second lifetime. So does a 4xx the server lists in
  `submit_retry.retry_statuses` (429, a momentarily full throttle),
  unless its `Retry-After` is longer than the lease can wait; any other
  4xx remains a refusal. A lease that is never submitted expires and the
  job goes back to the queue.
- When a lease carries a filter (a battlelog lease names the newest
  battle Elixir MCP already holds for that player), it drops the entries
  at or before it before submitting and reports how many it saw and
  dropped. The body stays the API's own array, just the new entries, so
  duplicates never cross the wire. It never parses a date to do this:
  the mark arrives in the API's own `battleTime` spelling and strings
  compare.
- It holds no AWS credentials and can reach nothing in the Elixir MCP
  cloud beyond three HTTPS endpoints. It never sees accounts, emails,
  or sessions — only public Clash Royale data.
- It caps how much of any response it will read: 8 MB from the Clash
  Royale API (a larger body is reported to Elixir MCP as an overflow),
  1 MB from Elixir MCP, 200 MB for an update. The limit applies while
  reading and after decompression, so an oversized answer cannot
  exhaust memory.
- Its log never carries either secret or a response body.

What the collector protects on your machine, and what it leaves to your
operating system on each platform, is in
[`docs/THREAT-MODEL.md`](docs/THREAT-MODEL.md).

## Contributing / architecture

The queue-message and API contracts are canonical in the main repo
([`jthingelstad/elixir-mcp`](https://github.com/jthingelstad/elixir-mcp),
`packages/contracts`) and enforced server-side; this repo's tests pin
the shapes it produces so drift fails here first. `AGENTS.md` is the
working guide; `docs/GO-PORT.md` is the design history. `main` must stay
releasable — CI (`go test` and the shell tests) gates it. Security
reports go through GitHub's private reporting, never a public issue:
see [`SECURITY.md`](SECURITY.md).

## License

MIT — see [LICENSE](LICENSE).

---

_This material is unofficial and is not endorsed by Supercell. For more
information see Supercell's Fan Content Policy:
www.supercell.com/fan-content-policy._
