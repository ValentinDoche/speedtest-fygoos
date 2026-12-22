# speedtest-fygoos

Speedtest for FygoOS (fnOS): internet speed tests from the NAS with Cloudflare and iperf3, history, automatic runs, Prometheus `/metrics`. Native, no Docker. Repo https://github.com/ValentinDoche/speedtest-fygoos, branch `main`. Follows the common package base (`../CLAUDE.md`); only this project's values and differences are listed here.

## Conventions

- English everywhere, one commit per feature, no attribution line. LF line endings.
- Go: `main.go` only parses flags and wires things; package `speedtest` does the work, one file per job (`manager.go`, `scheduler.go`, `store.go`, `config.go`, `metrics.go`, `server.go`, `view.go`, `meter.go`) and one file per provider (`provider_<name>.go`, implementing `Provider` in `result.go`). Standard library only (plus gateway-fygoos). Test names are sentences.
- Tests: `go test ./...` (run on Windows too). Live tests against the real services: `SPEEDTEST_LIVE=1 SPEEDTEST_IPERF=ping.online.net:5200-5209 go test -run Live -v ./speedtest`. `tests/integration.sh` in WSL before tagging.
- CI runs `tests/integration.sh` on x86-64 and on a native ARM64 runner (`ubuntu-24.04-arm`, job `test-arm64` in `release.yml`); both must pass before a release.
- Release through CI only, tag `v<manifest version>`, no previews. CI also installs and upgrades the package on a real FygoOS (`fygoos-test.yml` of openspeedtest-fygoos).
- Release notes: a `## <version>` section on top of `CHANGELOG.md`, published as is; a missing or malformed one stops the release. First line: the upstream version with a link to its release notes. Then `### Features`, `### Fixes`, `### Core` (upstream app update, gateway-fygoos) and `### CI/CD` (only when the build, test or release process changes, not the tests a version went through), in this order, only those with entries. One change per line, short and professional, ending with a link to the commit that makes it: `- Change. ([abc1234](https://github.com/<owner>/<repo>/commit/abc1234))`. List what changed since the last release, never a loose paragraph. `changelog` in the manifest (shown in the App Center): the same Features, Fixes and Core in one line.
- gateway-fygoos is pinned in `src/go.mod`, like a `package.json`. `check-upstream.yml` (every 8 h) bumps it on `main` when gateway-fygoos has a new minor or patch tag: it ships with the next version of the app, no release for the gateway alone. Exception: a security version (a line `Security: ...` in the tag message) bumps the package revision, tags and releases by itself, tests included. A major version opens an issue. A failed release opens an issue.
- UI design: Claude Design canvas https://claude.ai/artifact/1JJvcH5PRiaatm9oq34Kq4 (approved; 1100×596 window, nothing scrolls at page level, light and dark).

## Manifest

- `appname=speedtest`, `display_name=Speedtest`, own versioning `x.y.z-r`, `maintainer=ValentinD`.
- `run-as: package`. Default port 9798 (the usual speedtest exporter port).

## Providers (decided with the user)

- No Ookla (closed binary, license) and no nPerf (no Linux CLI). Cloudflare and iperf3, both implemented in Go: nothing downloaded at build time.
- Cloudflare: `speed.cloudflare.com` `/meta` (`colo` is an object: `iata`, `city`), `/__down?bytes=25000000`, `/__up` (8 MB bodies), 6 connections without HTTP/2, 10 s per direction. Ping/jitter = `cfL4` `rtt` / `rtt_var` from `Server-Timing` (µs), median of 12.
- iperf3: client protocol (cookie 37 bytes, JSON params with 4-byte length, states in `provider_iperf3.go`, stream ids 1, 3, 4, 5…). Reverse mode for download. Upload from the server's results JSON. Ping = TCP connect times of the download test (no extra connections). Silent server for 5 s or `ACCESS_DENIED` = busy: next port of the range.
- Presets (reachable on 2026-12-20): `ping.online.net:5200-5209` (default, full test passed), `ping6.online.net:5200-5209`, `iperf.he.net`. `bouygues.iperf.fr` and `iperf.par2.as49434.net` did not answer.

## Differences from the common base

- Own server (library `gateway.Serve`), no internal port. Routes with or without the prefix; `/metrics` at the root for Prometheus.
- Changes (run, stop, settings) only from the FygoOS window: socket (`gateway.FromSocket`), `X-Requested-With: speedtest`, not `X-Trim-Isadmin: false`. Through the port the UI is view-only; `/metrics` works when on.
- Data in the `Speedtest` shared folder: `config.json` (0600, holds the metrics token), `results.jsonl` (append, pruned to 30/90/365 days or kept).
- Automatic runs off by default (each run moves gigabytes on a fast line). Slots every N minutes from local midnight, quiet hours skip.

## Known limits

- One test at a time; a scheduled slot is skipped if a test is running.
- `speedtest_runs_total` restarts at 0 with the server.

## README images

Every image in `docs/screenshots/` is taken on FygoOS and renewed by each release (`hero` is the app window on `background.png`, the bare FygoOS desktop); a missing one blocks the release.

## Scope

- This repo only. A session working here handles this repo and nothing else: the other repos in `../` are read for context, never changed from here.
- Issues of the other repos are not handled here. A need found for another repo may be opened as an issue in that repo; its discussion, implementation and release belong to that repo.
- Cause outside this repo: when a bug or a vulnerability has its cause outside this repo (the upstream app, a dependency, the gateway, FygoOS), explain it to the owner and wait for the answer before starting a workaround here. Analysis may start at once, implementation may not. Give: where the cause is, what is proven and what is not, and the options (work around it here, report it upstream, change the configuration, do nothing).
