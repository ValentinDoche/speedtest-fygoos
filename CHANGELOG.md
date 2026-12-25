# Changelog

## 1.2.2-2

### Fixes

- An update no longer turns External access off or resets the port. ([23c25c9](https://github.com/ValentinDoche/speedtest-fygoos/commit/23c25c9))
- The option "Desktop icon opens" is removed: FygoOS did not apply the browser tab choice, so the desktop icon always opens the FygoOS window. The port stays usable in a browser with External access. ([4ff36dd](https://github.com/ValentinDoche/speedtest-fygoos/commit/4ff36dd))

## 1.2.1-1

### Fixes

- In the FygoOS mobile app, switching page no longer reloads the whole page. ([59526cf](https://github.com/ValentinDoche/speedtest-fygoos/commit/59526cf))

## 1.2.0-1

### Features

- The app fits phones, tablets and small windows: the page scrolls, in one column with the navigation at the bottom when the screen is narrow, and the buttons are large enough for a finger. ([db3ba4f](https://github.com/ValentinDoche/speedtest-fygoos/commit/db3ba4f))
- On small screens, the gauge gets smaller under an error message, so that Start stays in view. ([b67b6ab](https://github.com/ValentinDoche/speedtest-fygoos/commit/b67b6ab))
- On narrow screens, the history shows each test on two lines instead of a table row. ([571a1df](https://github.com/ValentinDoche/speedtest-fygoos/commit/571a1df))
- Below 1100 px, the history writes the reason of a failure, the "Slow" mark and the whole server name in the list, not only in a tooltip. ([6ef7275](https://github.com/ValentinDoche/speedtest-fygoos/commit/6ef7275))
- In a large or maximized window, the gauge, the chart and the numbers grow, up to 1600 px wide. ([a34e039](https://github.com/ValentinDoche/speedtest-fygoos/commit/a34e039))
- In a large window, the server name uses the room left by the ISP and the public IP. ([3628934](https://github.com/ValentinDoche/speedtest-fygoos/commit/3628934))
- Below 1100 px, the scrollbars follow the light or dark theme. ([d6cf82f](https://github.com/ValentinDoche/speedtest-fygoos/commit/d6cf82f))
- Below 1100 px, the labels of the gauge scale stay clear of the arc. ([7fe0f54](https://github.com/ValentinDoche/speedtest-fygoos/commit/7fe0f54))
- In one column, the Schedule page starts with the next run, and the keyboard follows the order on the screen. ([631834c](https://github.com/ValentinDoche/speedtest-fygoos/commit/631834c))

### Fixes

- Switching page no longer adds a step to the back button: the back arrow of the FygoOS mobile app leaves the app. ([cf73c82](https://github.com/ValentinDoche/speedtest-fygoos/commit/cf73c82))

### Core

- gateway-fygoos 1.3.0: a page that reloads by itself while an app does not answer (Speedtest has its own server and does not use it). ([4eb643d](https://github.com/ValentinDoche/speedtest-fygoos/commit/4eb643d))

## 1.1.3-1

### Fixes

- On the Metrics page, when the port is NAS only, the endpoint URL and the `prometheus.yml` target show `127.0.0.1` instead of the address of the browser window. ([a4486a4](https://github.com/ValentinDoche/speedtest-fygoos/commit/a4486a4))

## 1.1.2-1

### Features

- The iperf3 server field is a real dropdown that lists every preset, with a "Custom server…" entry to type another one. ([8166ccc](https://github.com/ValentinDoche/speedtest-fygoos/commit/8166ccc))

### Fixes

- The gauge moves smoothly instead of jumping twice a second, and pauses for one second between download and upload. ([a0e721d](https://github.com/ValentinDoche/speedtest-fygoos/commit/a0e721d))
- The gauge ends on "Done", "Stopped" or "Failed" instead of a speed; the results stay in the cards. ([a0e721d](https://github.com/ValentinDoche/speedtest-fygoos/commit/a0e721d))

## 1.1.1-2



### Core

- Security update of the shared gateway: gateway-fygoos v1.2.1. ([3a9d11f](https://github.com/ValentinDoche/speedtest-fygoos/commit/3a9d11f))

## 1.1.1-1

### Fixes

- Only the FygoOS window of an admin can run tests, change settings or see the metrics token: on the socket of the app, a request from another local user or without the admin header of FygoOS is refused. Local scripts that post to the socket without root no longer work. ([6d2b86e](https://github.com/ValentinDoche/speedtest-fygoos/commit/6d2b86e))

## 1.1.0-1

### Features

- A failed test says why it failed, and in which phase. ([9d0713a](https://github.com/ValentinDoche/speedtest-fygoos/commit/9d0713a))
- The CSV export has the reason and the phase of failed tests. ([ee9ccb1](https://github.com/ValentinDoche/speedtest-fygoos/commit/ee9ccb1))
- Automatic runs have their own iperf3 server. ([860a70d](https://github.com/ValentinDoche/speedtest-fygoos/commit/860a70d))
- Automatic runs of both providers show which test is in progress. ([ba6f849](https://github.com/ValentinDoche/speedtest-fygoos/commit/ba6f849))
- The data used by a test and by a day of automatic runs is shown before you start them. ([aad8364](https://github.com/ValentinDoche/speedtest-fygoos/commit/aad8364))
- The history chart has one curve per provider, in Mbps. ([4cb1370](https://github.com/ValentinDoche/speedtest-fygoos/commit/4cb1370))
- Tests under half the usual download speed are in red in the history. ([2f8fb95](https://github.com/ValentinDoche/speedtest-fygoos/commit/2f8fb95))
- Last runs lists manual tests too, marked Auto or Manual. ([ffc011a](https://github.com/ValentinDoche/speedtest-fygoos/commit/ffc011a))
- The metrics token is hidden on the Metrics page, and replacing or deleting it asks for a confirmation. ([9b32c47](https://github.com/ValentinDoche/speedtest-fygoos/commit/9b32c47))
- The app warns when the settings were reset or when the shared folder is missing. ([b305f48](https://github.com/ValentinDoche/speedtest-fygoos/commit/b305f48))
- A view-only window says why, and where to run tests. ([e762795](https://github.com/ValentinDoche/speedtest-fygoos/commit/e762795))
- The app settings say that a browser tab is view-only. ([26af2ca](https://github.com/ValentinDoche/speedtest-fygoos/commit/26af2ca))
- A lost connection, a history that failed to load and an empty filter each have their own message. ([7e63947](https://github.com/ValentinDoche/speedtest-fygoos/commit/7e63947))
- Clearer numbers, dates and lists. ([e1d8660](https://github.com/ValentinDoche/speedtest-fygoos/commit/e1d8660))

### Fixes

- Damaged settings no longer delete old results: a copy is kept and the valid settings are recovered. ([60b48fb](https://github.com/ValentinDoche/speedtest-fygoos/commit/60b48fb))
- A cut or very long line in the history no longer loses other results. ([4604356](https://github.com/ValentinDoche/speedtest-fygoos/commit/4604356))
- A stopped test is never saved as a result. ([bd3b918](https://github.com/ValentinDoche/speedtest-fygoos/commit/bd3b918))
- Stop ends the whole automatic run, not only the test in progress. ([bbf1362](https://github.com/ValentinDoche/speedtest-fygoos/commit/bbf1362))
- Automatic runs take place every day even when all their times are in the quiet hours, and stay on time when the clock changes. ([6d35eab](https://github.com/ValentinDoche/speedtest-fygoos/commit/6d35eab))
- Cloudflare transfers that are refused no longer count in the speed. ([bd1625c](https://github.com/ValentinDoche/speedtest-fygoos/commit/bd1625c))
- The iperf3 ping no longer includes the DNS lookup. ([151e53e](https://github.com/ValentinDoche/speedtest-fygoos/commit/151e53e))
- iperf3 tries the next port when a connection is refused. ([7cd55a8](https://github.com/ValentinDoche/speedtest-fygoos/commit/7cd55a8))
- Wrong answers from an iperf3 server no longer give absurd speeds. ([7915081](https://github.com/ValentinDoche/speedtest-fygoos/commit/7915081))
- Impossible speeds are refused instead of breaking the page. ([b74e2f1](https://github.com/ValentinDoche/speedtest-fygoos/commit/b74e2f1))
- Uninstall deletes only the files of Speedtest in the shared folder. ([a0d2789](https://github.com/ValentinDoche/speedtest-fygoos/commit/a0d2789))
- The app starts again after a crash or a power cut. ([e03112e](https://github.com/ValentinDoche/speedtest-fygoos/commit/e03112e))
- The page keeps the focus and the clicks while it updates. ([f954333](https://github.com/ValentinDoche/speedtest-fygoos/commit/f954333))
- Long IPv6 addresses stay in their card. ([60e1e06](https://github.com/ValentinDoche/speedtest-fygoos/commit/60e1e06))
- Security headers are on every response. ([6c13d61](https://github.com/ValentinDoche/speedtest-fygoos/commit/6c13d61))
- Settings that lost their history or metrics token entry no longer delete old results or open the metrics. ([688dd62](https://github.com/ValentinDoche/speedtest-fygoos/commit/688dd62))
- Automatic runs take place on the day the clock goes forward in every time zone. ([89a9038](https://github.com/ValentinDoche/speedtest-fygoos/commit/89a9038))
- A Cloudflare test whose transfers all failed is no longer shown as a success. ([9b8b055](https://github.com/ValentinDoche/speedtest-fygoos/commit/9b8b055))
- An iperf3 upload that never reached the server is no longer shown as a success. ([90c6a1f](https://github.com/ValentinDoche/speedtest-fygoos/commit/90c6a1f))
- A slow disk no longer freezes the page and the test while settings are saved. ([d2f51ac](https://github.com/ValentinDoche/speedtest-fygoos/commit/d2f51ac))
- A start that fails no longer leaves a server running. ([4d54b45](https://github.com/ValentinDoche/speedtest-fygoos/commit/4d54b45))
- The shared folder is found when its path ends with a slash. ([4d54b45](https://github.com/ValentinDoche/speedtest-fygoos/commit/4d54b45))
- A double-click on Start no longer stops the test. ([5b64306](https://github.com/ValentinDoche/speedtest-fygoos/commit/5b64306))

### Core

- gateway-fygoos 1.2.0: UID of the process connected to the socket. ([6b8730a](https://github.com/ValentinDoche/speedtest-fygoos/commit/6b8730a))

### CI/CD

- Built with Go 1.27; a known vulnerability in the code blocks the release. ([990f648](https://github.com/ValentinDoche/speedtest-fygoos/commit/990f648))
- Every pull request and every change on `main` is tested. ([4b92286](https://github.com/ValentinDoche/speedtest-fygoos/commit/4b92286))
- Only the tested package is published, with a build provenance attestation. ([4238aba](https://github.com/ValentinDoche/speedtest-fygoos/commit/4238aba))
- A failed release opens a single issue, which says when only the screenshots failed. ([533c9f9](https://github.com/ValentinDoche/speedtest-fygoos/commit/533c9f9))

## 1.0.0-2

First release.

### Features

- Cloudflare and iperf3 tests: ping, jitter, download and upload. ([8859ca7](https://github.com/ValentinDoche/speedtest-fygoos/commit/8859ca7))
- History with averages, chart and CSV export. ([b49269f](https://github.com/ValentinDoche/speedtest-fygoos/commit/b49269f))
- Automatic runs with quiet hours. ([b49269f](https://github.com/ValentinDoche/speedtest-fygoos/commit/b49269f))
- Prometheus `/metrics` endpoint, off by default. ([b49269f](https://github.com/ValentinDoche/speedtest-fygoos/commit/b49269f))
- Test, History, Schedule and Metrics pages in a FygoOS window. ([559e66f](https://github.com/ValentinDoche/speedtest-fygoos/commit/559e66f))
