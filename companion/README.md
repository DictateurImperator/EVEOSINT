# EVEOSINT Companion — Windows Gamelog reader

The Companion is an experimental, native Windows application that reads EVE Online's
Gamelogs, displays local combat statistics, and sends selected characters' observations
to EVEOSINT. This directory contains the source for Companion **021**, including its
single-file Windows launcher. The server-side collector is elsewhere in this repository.

## What the application does

1. Detects the Windows Documents folder and proposes `Documents\EVE\logs\Gamelogs`.
   You can choose a different Gamelogs folder.
2. Reads session headers to identify characters. The reader examines matching session
   `.txt` files in Gamelogs and its `old` subfolder, newest first. It does not scan Chatlogs
   or unrelated subfolders.
3. Opens your default browser for **EVE Online SSO**. Authenticate each character you
   want to add, then choose which authenticated characters to send.
4. Starts monitoring when you click **Start**. **Include history** is off by default;
   enabling it also imports existing sessions, including those in `old`.
5. Shows outgoing damage and healing per second, averaged over the last 60 seconds,
   plus outgoing damage and healing totals over the last five minutes. These displays
   are local to the application.
6. Uploads live event batches approximately once an hour. A detected destruction signal
   triggers a 30-minute summary without waiting for the hourly interval. History imports
   and explicitly requested replays can also send batches immediately.

## Read-only access to EVE

The application opens EVE log files for **reading only**. It does not change or delete
those files, read game memory, inject code, capture the screen, automate input, activate
modules, or send commands to the EVE client. It has its own window, not an in-game overlay.

It writes its own settings, checkpoints, queued uploads and session credential under:

```text
%LOCALAPPDATA%\EVEOSINT\LogReader\
```

The launcher also extracts and starts the matching Companion executable inside that
application data folder. It does not install a service or register itself to start with Windows.

## What is sent to EVEOSINT

Uploads go over HTTPS to `https://www.eveosint.com`. The application makes collector
status and authentication requests as well as sending event batches and death summaries.

Event records can contain:

- The observing character's ID and name, UTC event time, event type and event identifier.
- Logged damage, healing, capacitor transfers, ships, modules and other involved pilots'
  names or affiliations when present in the log.
- The original Gamelog record, including markup and continuation lines. For recent
  records this can also include jumps, warps, notifications and other Gamelog messages.

The Companion sends its application version with authentication and collector requests.
The server checks compatibility before accepting uploads. If the installed version is
unsupported, collection pauses and the application offers **Download update**. Queued
uploads and the SSO credential remain on this device. The button opens the download
page; it does not automatically install or run a replacement executable. The version
header is a compatibility check, not proof that the client or its logs are genuine.

The client applies the following upload policy:

| Event age or context | Event records eligible for upload |
| --- | --- |
| Up to seven days old | All recognized timestamped Gamelog record categories |
| More than seven days old | Incoming/outgoing damage, shield and armor repairs, outgoing hull repairs, and incoming/outgoing capacitor transfers |
| Server requests a specific replay period | All timestamped records in that period, for selected and authorized characters |

A death summary contains the observing character, the destruction signal's UTC time,
the previous 30 minutes' outgoing damage/healing/capacitor totals, and aggregated
incoming shield/armor healing and capacitor donors. These summaries are separate
from the raw-event upload policy. A log without a destruction signal cannot produce
that client-side death summary.

**The seven-day rule above controls what this client sends. It is not a promise that
all server-side records or summaries are deleted after seven days.**

Other pilots named in an authorized character's log remain part of the observations;
they do not have to authenticate for their names to appear in that character's upload.
Their presence does not authorize uploading their own character's log stream.

## Authentication and credentials

- Your EVE account password is entered only on CCP's official `login.eveonline.com`
  page. Neither the Companion nor EVEOSINT receives it.
- The server uses the [official EVE SSO flow](https://developers.eveonline.com/docs/services/sso/)
  with PKCE and validates the signed identity token. No private ESI scopes are requested.
- This login authorizes **collector uploads only**. It does not create a website login,
  grant access to private pages, or give Admin permissions.
- The server returns a personal EVEOSINT collector session. There is no shared embedded
  upload token and no CCP client secret in this application.
- On Windows, the personal collector credential is protected using the current Windows
  user's **DPAPI** and saved as `sso-session.bin`. It is not saved in `settings.json`.
  The server stores a hash of the collector token. Collector sessions currently expire
  after 30 days; reconnect when required.
- The server does not retain CCP access or refresh tokens after identity verification.
- **Disconnect** stops collection and removes the local session credential. It also
  attempts to revoke that collector session on the server when the server is reachable.

The local settings, event checkpoints and upload queue are **not encrypted** by this
application. They can contain game observations. Keep the application data directory
private; deleting the downloaded EXE alone does not remove that directory.

## Upload integrity and limitations

The server rejects ingestion without a valid personal collector session, and checks
that each observing character belongs to that session's authenticated character list.
These checks run on the server, independently of the desktop interface.

**SSO verifies the character's identity, not the truth of a local log.** A user can edit
local files or modify this open source client. Uploaded observations must therefore
be treated as player-supplied evidence, not CCP-certified killmails. This source release
is not a guarantee of immunity from vulnerabilities or abuse, or a claim of CCP approval.

The collector stores uploads and receipt times. Killmail matching, support attribution
and recalculation are separate server-side operations; receiving a batch does not run
those calculations in the request. The client preserves queued work for retries and
pauses collection when the server reports maintenance. Successfully acknowledged
progress is remembered locally.

## Building from source

End users do not need Go or Python to run a built EXE. The following requirements are
for developers building the single-file launcher from this source:

- Python 3.9 or later.
- A recent Go toolchain for the Windows 10+ x86, x64 and ARM64 payloads.
- A separate **Go 1.20.x** toolchain for the Windows 7/8 x86 and x64 payloads and the
  x86 launcher. Older Windows versions remain subject to browser, certificate and OS
  limitations; this is not a claim that every Windows installation is supported.

From this directory, provide the two installed Go executables:

```sh
python build.py --go /path/to/recent/go --legacy-go /path/to/go1.20/bin/go
```

On Windows, use the corresponding paths to `go.exe`. The script runs unit tests,
cross-compiles the five reader payloads, generates the launcher's embedded payloads,
tests architecture selection and extraction, then produces:

```text
dist/EVEOSINT-Companion-021.exe
dist/EVEOSINT-Companion-021.exe.sha256
```

The output is one launcher EXE that chooses a matching payload locally. No additional
runtime download is required. Generated payloads and binaries are ignored by Git.
The script does not download toolchains, upload artifacts, publish releases, or deploy
anything to the website. Building does not authenticate to CCP or upload game logs.

For reader-only unit tests:

```sh
go test ./...
```

The launcher tests need the generated payloads, so run `build.py` before running
`go test ./...` inside `launcher`.

## Source map

| Files | Responsibility |
| --- | --- |
| `main.go`, `connect.go`, `desktop_windows.go`, `screen.go`, `*_screen.go` | Native window, local settings and collection controls |
| `platform_windows.go`, `folder_dialog_windows.go` | Windows folder selection and read-only log access |
| `parser.go`, `reader.go`, `filters.go` | Session discovery and event parsing |
| `summaries.go`, `meters.go` | Local 30-minute summaries and combat counters |
| `collection_policy.go`, `pipeline.go`, `delivery.go` | Upload filtering, checkpoints, batching and retries |
| `sso.go`, `sso_windows.go` | CCP connection handoff and Windows credential protection |
| `launcher/`, `build.py` | Architecture selection and build packaging |
| `*_test.go` | Synthetic automated test cases |

This component uses the repository's [AGPL-3.0 license](../LICENSE).
