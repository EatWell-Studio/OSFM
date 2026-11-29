# Contributing to OSFM

Thanks for your interest in OSFM! This document explains how to report problems, propose changes and submit work.

## Where to go

| You want to… | Please use |
| --- | --- |
| Report a bug | [GitHub issues](../../issues/new/choose) → "Bug report" |
| Suggest a feature | [GitHub issues](../../issues/new/choose) → "Feature request" |
| Report a security vulnerability | **Privately**, see [SECURITY.md](SECURITY.md) |

## Ground rules

- Be respectful and constructive.
- The trust model is the product: changes that touch registration, invitations, visibility of recommendations or anything that could expose a member's identity get extra scrutiny and must come with tests.
- Never commit real instance data — member names, recommendations, database files, uploads — not even as test fixtures. Use made-up data.
- Map data: follow the [OpenStreetMap licence and attribution rules](https://www.openstreetmap.org/copyright). Never copy data from commercial map providers (Google, Amap/Gaode, Baidu, Dianping, …) into this repository or into OpenStreetMap.
- Discuss larger changes in an issue before writing code, so nobody wastes effort.

## What does not belong in this repository

This is a public repository. The following are kept out by `.gitignore` **and** rejected by a check that runs in CI and in the pre-commit hook (`bin/check-private-paths.sh`), so `git add -f` will not get them in either:

- Configuration and instructions of AI coding assistants (`CLAUDE.md`, `.claude/`, `.mcp.json`, `AGENTS.md`, `.cursor/`, …)
- Internal documents (`docs/internal`)
- Secrets (`.env`, keys, credentials) and instance data (`*.sqlite`, `*.db`, `data/`, `uploads/`, backups)
- Map tile extracts (`*.pmtiles`, `*.mbtiles`, `*.osm.pbf`) and any symbolic link

Install the hook once after cloning:

```bash
bin/install-hooks.sh
```

## Before opening a pull request

Run all checks locally; CI runs the same ones and every pull request has to pass them:

```bash
pnpm --dir web install
bin/gate.sh
```

`bin/gate.sh` needs Go (version in `go.mod`), golangci-lint v2, Node.js 22+ and pnpm. It stops at the first failing step and shows its last lines; the full output of every step is in `../osfm-gate-output/<checkout directory name>/`.

### API types

The web app's types of the M2 API, `web/src/api/types.gen.ts`, are generated from the request and response types of `internal/api` by [tygo](https://github.com/gzuidhof/tygo) (a Go tool dependency in `go.mod`, configured in `tygo.yaml`). After changing those Go types, generate the file again and commit it with the change; `bin/check-api-types.sh` (a gate step and a CI step) fails when it is out of date:

```bash
go tool tygo generate
```

### End-to-end tests

The end-to-end tests (`web/e2e/`, Playwright) start the real binary on an empty data directory and walk through the first-start setup, invitations, registration and sign-in with password + TOTP and with a passkey, the map and an ended session, then the credential flows: adding and removing passkeys, new recovery codes, recovery with a recovery code on a new phone, and a reset link from the admin page's member list after a re-verification, in Chromium with a phone-sized viewport. A second instance, set up through the API by the global setup, is shared by the feature specs (`web/e2e/<feature>.e2e.ts`): `web/e2e/support/shared.ts` gives its maintainer, creates members through the API (`inviteMember`) and opens signed-in phones on it (`newSharedPerson`); each spec file adds its own data and leaves the shared maintainer signed in. `web/e2e/scenarios.e2e.ts` chains the features along the core scenarios (record a place, record what the group said, find a place in another city and navigate there, share it, a maintainer's edit, reports and their review, leaving, the exports), in a second made-up city that it adds to the shared instance and removes again. They take about five minutes (a TOTP sign-in waits for the next 30-second step). CI runs them in the `E2E (Chromium)` job, which then runs the first scenarios (S2, S3, S1) once more in WebKit with an iPhone viewport (`OSFM_E2E_WEBKIT=1`, below); `bin/gate.sh` runs them only when asked:

```bash
bin/gate.sh --e2e                  # every gate step, then the end-to-end tests against the binary the gate built
```

Or on their own, from a built web app:

```bash
pnpm --dir web run build
pnpm --dir web run e2e             # builds the binary with `go build`, unless OSFM_E2E_BINARY points at one
```

The browser is Playwright's Chromium when it is installed (`pnpm --dir web exec playwright install chromium`), otherwise the installed Google Chrome. `OSFM_E2E_CHANNEL=chrome` forces Google Chrome, `OSFM_E2E_CHANNEL=bundled` Playwright's Chromium. The server runs on a free port of 127.0.0.1 and is opened as `http://localhost:<port>` (passkeys need `localhost`); it trusts `X-Forwarded-For` as behind a reverse proxy, and each browser context sends an address of its own, so that the sign-in rate limits count each test phone separately. To make a session stale for the re-verification step, the tests move its verification time back in the database of the data directory; `OSFM_E2E_KEEP_DATA=1` keeps the data directories. `OSFM_E2E_WEBKIT=1` runs only those first scenarios, in Playwright's WebKit (`pnpm --dir web exec playwright install webkit`), with outputs in `web/test-results-webkit/`. Traces of each browser, screenshots of a failed step and the server logs (`osfm-server.log`, `osfm-server-shared.log` for the shared instance) are in `web/test-results/`. Only made-up data is used; the basemap tiles are generated by the test (`web/e2e/support/archive.ts`).

## Branches, commits and pull requests

- `main` is protected: no direct pushes, no force pushes; every change arrives through a pull request and is squash-merged.
- Branch names: `t0xx-short-description` for planned tasks, `fix-…`, `docs-…` or `chore-…` otherwise.
- Use short, imperative commit subjects and reference the task or issue when there is one:

```
T003: store recommendations with a stable UUID
Fix #12: keep pseudonyms out of the export
```

- The pull request description explains *why*, not only *what*.

## Developer Certificate of Origin (sign-off required)

To make sure every contribution can be distributed under the project's license, all commits must be signed off. By adding a `Signed-off-by` line you certify the [Developer Certificate of Origin 1.1](https://developercertificate.org/): that you wrote the contribution or otherwise have the right to submit it under the project's license.

```bash
git commit -s -m "Your message"
```

Pull requests with unsigned commits cannot be merged.
