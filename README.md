<div align="center">

<img src="package/ICON_256.PNG" width="96" alt="Speedtest icon">

# Speedtest for FygoOS

Test your NAS's internet speed (download, upload, ping) from the FygoOS desktop, on demand or on a schedule, with a history and a Prometheus endpoint.

[![Release](https://img.shields.io/github/v/release/ValentinDoche/speedtest-fygoos?label=release)](../../releases/latest)
[![Support me on Ko-fi](https://img.shields.io/badge/Ko--fi-Support_me-2EA44F?logo=kofi&logoColor=white)](https://ko-fi.com/valentindoche/donate)

<img src="docs/screenshots/hero-1.1.2-1.png" width="860" alt="Speedtest running in a FygoOS window">

</div>

## Features

- **Two providers**: Cloudflare (nearest Cloudflare site, nothing to set up) and iperf3 (public iperf3 servers, or `iperf3 -s` on a PC of your network). No third-party binary, no license to accept.
- **Live test**: ping and jitter, then download and upload, shown as they run.
- **History**: averages, a chart and the list of tests over 7, 30 or 90 days, CSV export.
- **Automatic runs**: every 30 min to 24 h, Cloudflare, iperf3 or both, with quiet hours.
- **Prometheus**: `/metrics` endpoint (off by default), with an optional bearer token.
- **Opens in a FygoOS window**, for admins, and follows the FygoOS theme. One package for ARM64 and x86-64, no Docker.

## Install

You need **FygoOS 1.2.1010 or later** (System Settings → Device Information shows your version).

1. Download `speedtest.fpk` from the [latest release](../../releases/latest), or [build it](#build).
2. In FygoOS, open **App Center → Manual install** and pick the file. The package is unsigned, so FygoOS shows a warning. From 1.1.0 on, you can check first that the file was built from this repository, with the [GitHub CLI](https://cli.github.com): `gh attestation verify speedtest.fpk --repo ValentinDoche/speedtest-fygoos`.
3. Open **Speedtest** from the desktop and press **Start**.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/install-1.1.2-1.png" alt="Install form"></td>
    <td width="50%"><img src="docs/screenshots/app-center-1.1.2-1.png" alt="Speedtest in the App Center"></td>
  </tr>
  <tr>
    <td align="center"><sub>Install form</sub></td>
    <td align="center"><sub>Speedtest in the App Center</sub></td>
  </tr>
</table>

## Port and external access

- The app listens on a port (default 9798): on the NAS only, or on your network with **External access** (app settings). The port serves the app and `/metrics`.
- Tests and settings can only be changed from the FygoOS window, by an admin. Local scripts that post to the socket of the app are refused unless they run as root and send the admin header of FygoOS. Through the port, the app is view-only. So is the desktop icon when you set it to open a browser tab.
- The FygoOS window shares the FygoOS origin; the port serves plain HTTP (use HTTPS through a reverse proxy beyond your network).
- Settings and history are in the **Speedtest** shared folder (`config.json`, `results.jsonl`). The metrics token is stored there too.

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/settings-1.1.2-1.png" alt="External access and port"></td>
    <td width="50%"><img src="docs/screenshots/settings-general-1.1.2-1.png" alt="Address in FygoOS, no port"></td>
  </tr>
  <tr>
    <td align="center"><sub>External access and port</sub></td>
    <td align="center"><sub>Address in FygoOS, no port</sub></td>
  </tr>
</table>

### Prometheus

Turn on `/metrics` in the **Metrics** page and External access in the app settings, then:

```yaml
- job_name: speedtest
  scrape_interval: 5m
  static_configs:
    - targets: ['<nas>:9798']
```

With a token, add `authorization: { credentials: <token> }`. Metrics: `speedtest_download_bits_per_second`, `speedtest_upload_bits_per_second`, `speedtest_ping_seconds`, `speedtest_jitter_seconds` (last successful test per provider), `speedtest_last_run_timestamp_seconds`, `speedtest_up`, `speedtest_runs_total`.

## Updates

New versions come as new packages. Settings and history are kept. When you uninstall, you choose whether to keep them or delete them. Only the files of Speedtest are deleted: anything else you put in the **Speedtest** shared folder stays there.

## Build

Requires Go 1.27 or later, Python 3.9 or later (`python3` or `python`) and [fnpack](https://developer.fnnas.com).

```bash
FNPACK=/path/to/fnpack bash build.sh
```

Output: `dist/speedtest.fpk`. `tests/integration.sh` installs and runs the package the way FygoOS does, on Linux (x86-64 or ARM64) or in WSL. Live provider tests: `SPEEDTEST_LIVE=1 SPEEDTEST_IPERF=ping.online.net:5200-5209 go test -run Live -v ./speedtest` in `src`.

## How it works

- **Cloudflare**: `speed.cloudflare.com` (`/meta`, `/__down`, `/__up`), 6 connections for 10 s each way. Ping and jitter are the TCP round-trip time and its variation that Cloudflare measures on the connection.
- **iperf3**: a Go client speaking the iperf3 protocol (TCP, 4 streams, 10 s each way, download in reverse mode). Upload speed comes from the server's byte count. Ping is the TCP connection time. Servers given as `host`, `host:port` or `host:first-last` (a port that is busy or refuses the connection is skipped).
- The first 2 s of each direction are left out (TCP slow start).
- The server uses [gateway-fygoos](https://github.com/ValentinDoche/gateway-fygoos) for the FygoOS window and the port.

## Credits

- [Cloudflare speed test](https://speed.cloudflare.com) endpoints.
- [iperf3](https://github.com/esnet/iperf) protocol (ESnet), and the operators of public iperf3 servers.
