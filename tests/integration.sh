#!/bin/bash
# Integration test: install and run the built package the way FygoOS does,
# then check the socket, the localhost port, External access, the desktop
# entry, an upgrade, data of an old version, a stale socket and the uninstall.
# Used by the test and release workflows; also runs in WSL.
#   tests/integration.sh [package.fpk]
set -u
APP=speedtest PREFIX=/app/speedtest PORT=19798 SHARE=Speedtest OK="200"
PKG="${1:-dist/speedtest.fpk}"
W="$(mktemp -d)" && [ -d "$W" ] || exit 1
fails=0

check() { # name, expected (regex), actual
  if [[ "$3" =~ ^($2)$ ]]; then echo "ok   $1 ($3)"; else echo "FAIL $1: got '$3', want '$2'"; fails=$((fails + 1)); fi
}
code() { curl -s -m 5 -o /dev/null -w '%{http_code}' "$@"; }
sock() { code --unix-socket "$W/app/app.sock" "$@"; }
dump() { echo "--- error file"; cat "$W/err" 2>/dev/null; echo "--- logs"; tail -n 30 "$W"/var/*.log "$W"/var/*.out 2>/dev/null; }
cleanup() {
  [ -z "${other:-}" ] || kill "$other" 2>/dev/null
  bash "$W/pkg/cmd/main" stop >/dev/null 2>&1
  rm -rf "$W"
}
trap cleanup EXIT

mkdir -p "$W/pkg" "$W/app" "$W/var"
tar -xzf "$PKG" -C "$W/pkg" && tar -xzf "$W/pkg/app.tgz" -C "$W/app" || { echo "FAIL cannot extract $PKG"; exit 1; }
cp "$W/app/ui/config" "$W/entry" # as shipped: no script may change it
export TRIM_APPDEST="$W/app" TRIM_PKGVAR="$W/var" TRIM_TEMP_LOGFILE="$W/err" TRIM_APPNAME="$APP"
if [ -n "$SHARE" ]; then
  mkdir -p "$W/share/$SHARE"
  export TRIM_DATA_SHARE_PATHS="$W/share/$SHARE"
fi
lan="$(hostname -I | awk '{print $1}')"
cmd() { bash "$W/pkg/cmd/$1" "${@:2}" >/dev/null 2>&1; echo $?; }

check "no CRLF in cmd/*" 0 "$(grep -l $'\r' "$W"/pkg/cmd/* | wc -l)"
check "cmd/main is executable" yes "$([ -x "$W/pkg/cmd/main" ] && echo yes || echo no)"

check install_callback 0 "$(wizard_port=$PORT wizard_port_access=false cmd install_callback)"
saved() { tr '\n' ' ' < "$W/var/settings"; }
check "install: settings from the form" "port_access=false port=$PORT " "$(saved)"
r="$(cmd main start)"; check start 0 "$r"; [ "$r" = 0 ] || dump
check status 0 "$(cmd main status)"
sleep 2
check "socket answers" "$OK" "$(sock "http://x$PREFIX/")"
check "localhost port answers" "$OK" "$(code "http://127.0.0.1:$PORT$PREFIX/")"
check "LAN blocked" 000 "$(code "http://$lan:$PORT$PREFIX/")"
check "CSP header" 1 "$(curl -s -m 5 -o /dev/null -D - -H 'Accept: text/html' --unix-socket "$W/app/app.sock" "http://x$PREFIX/" | grep -ci '^content-security-policy:')"
entry() { grep -q '"type": "iframe"' "$W/app/ui/config" && cmp -s "$W/entry" "$W/app/ui/config" && echo window || echo changed; }
check "desktop entry is a window" window "$(entry)"

check "External access on" 0 "$(wizard_port=$PORT wizard_port_access=true cmd config_callback)"
sleep 6
check "LAN open" "$OK" "$(code "http://$lan:$PORT$PREFIX/")"
check "desktop entry still a window" window "$(entry)"

check "External access off" 0 "$(wizard_port=$PORT wizard_port_access=false cmd config_callback)"
sleep 6
check "LAN closed again" 000 "$(code "http://$lan:$PORT$PREFIX/")"

# Settings of 1.2.1-1 and earlier, with the browser tab that no longer exists.
old_settings() { printf 'port_access=true\nport=%s\nopen_mode=tab\n' "$PORT" > "$W/var/settings"; }
old_settings
sleep 6
check "old settings: LAN open" "$OK" "$(code "http://$lan:$PORT$PREFIX/")"
check "old settings: saved again" 0 "$(wizard_port=$PORT wizard_port_access=false wizard_open_mode=tab cmd config_callback)"
check "old settings: open_mode gone" 0 "$(grep -c open_mode "$W/var/settings")"
check "old settings: desktop entry is a window" window "$(entry)"
sleep 6
check "old settings: LAN closed again" 000 "$(code "http://$lan:$PORT$PREFIX/")"

check "port 80 refused" 1 "$(wizard_port=80 cmd config_callback)"
echo keep > "$W/target"
mv "$W/var/settings" "$W/settings.bak" && ln -s "$W/target" "$W/var/settings"
check "symlinked settings refused" 1 "$(wizard_port=$PORT cmd config_callback)"
check "symlink target untouched" keep "$(cat "$W/target")"
rm -f "$W/var/settings" && mv "$W/settings.bak" "$W/var/settings"

# App checks: API, metrics off then on, changes refused from the port.
check "state API" 200 "$(sock "http://x$PREFIX/api/state")"
check "metrics off by default" 404 "$(code "http://127.0.0.1:$PORT/metrics")"
post() { curl -s -m 5 -o /dev/null -w '%{http_code}' -H 'Content-Type: application/json' -H 'X-Requested-With: speedtest' -d "$2" "${@:3}" "$1"; }
check "change from the port refused" 403 "$(post "http://127.0.0.1:$PORT$PREFIX/api/settings" '{"metricsOn":true}')"

# On the socket, only root (the FygoOS gateway) may make changes, with the
# header of an admin. This test is not root: the packaged server refuses it,
# whatever it says.
window() { post "http://x$PREFIX/api/settings" "$1" "${@:2}" --unix-socket "$W/app/app.sock"; }
state() { curl -s -m 5 "$@" --unix-socket "$W/app/app.sock" "http://x$PREFIX/api/state"; }
has() { [[ "$1" == *"$2"* ]] && echo yes || echo no; }
check "change by a local user refused" 403 "$(window '{"metricsOn":true}')"
check "change by a local user, as an admin, refused" 403 "$(window '{"metricsOn":true}' -H 'X-Trim-Isadmin: true')"
check "refused changes: metrics still off" 404 "$(code "http://127.0.0.1:$PORT/metrics")"

# The same package with this user allowed in place of root: a copy of cmd/main
# that only adds -socket-uids.
check "cmd/main does not pass -socket-uids" 0 "$(grep -c -e -socket-uids "$W/pkg/cmd/main")"
sed "s/ -data \"\$data\"/& -socket-uids $(id -u)/" "$W/pkg/cmd/main" > "$W/pkg/cmd/main-allowed"
check "copy of cmd/main with -socket-uids" 1 "$(grep -c -e "-data \"\$data\" -socket-uids $(id -u) " "$W/pkg/cmd/main-allowed")"
check "stop before the allowed server" 0 "$(cmd main stop)"
check "start of the allowed server" 0 "$(cmd main-allowed start)"
sleep 2
check "change from the window" 200 "$(window '{"metricsOn":true}' -H 'X-Trim-Isadmin: true')"
check "metrics on" 200 "$(code "http://127.0.0.1:$PORT/metrics")"
check "settings in the shared folder" yes "$([ -f "$W/share/$SHARE/config.json" ] && echo yes || echo no)"

# Same request without the header FygoOS adds, or with one that is not an admin's.
check "change without the admin header refused" 403 "$(window '{"metricsOn":true}')"
check "change by a non-admin refused" 403 "$(window '{"metricsOn":true}' -H 'X-Trim-Isadmin: false')"
check "change with two admin headers refused" 403 "$(window '{"metricsOn":true}' -H 'X-Trim-Isadmin: true' -H 'X-Trim-Isadmin: true')"

# The metrics token is only shown to who may change it.
check "token set from the window" 200 "$(window '{"metricsAuth":"token"}' -H 'X-Trim-Isadmin: true')"
token="$(sed -n 's/.*"token": *"\([0-9a-f]*\)".*/\1/p' "$W/share/$SHARE/config.json")"
check "token in the settings" yes "$([ -n "$token" ] && echo yes || echo no)"
check "token shown to an admin" yes "$(has "$(state -H 'X-Trim-Isadmin: true')" "\"token\":\"$token\"")"
check "token hidden without the admin header" yes "$(has "$(state)" '"token":"hidden"')"
check "stop of the allowed server" 0 "$(cmd main stop)"
check "start of the packaged server again" 0 "$(cmd main start)"
sleep 2
check "token hidden from a local user" yes "$(has "$(state -H 'X-Trim-Isadmin: true')" '"token":"hidden"')"
check "refusal in the log" yes "$([ "$(grep -c "socket peer uid=$(id -u) is not allowed" "$W/var/server.log")" -ge 1 ] && echo yes || echo no)"

# The security headers are on every response, not only on the page.
headers() { curl -s -m 5 -o /dev/null -D - "$@" | tr -d '\r'; }
for path in "$PREFIX" "$PREFIX/" "$PREFIX/api/state" "$PREFIX/api/export.csv" "$PREFIX/app.js" "$PREFIX/missing" /metrics; do
  check "CSP with frame-ancestors on $path" 1 "$(headers "http://127.0.0.1:$PORT$path" | grep -i '^content-security-policy:' | grep -c "frame-ancestors 'self'")"
  check "nosniff on $path" 1 "$(headers "http://127.0.0.1:$PORT$path" | grep -ci '^x-content-type-options: nosniff$')"
done

# A port held by another program, here a second copy of the server.
BUSY=$((PORT + 1))
case "$(uname -m)" in aarch64|arm64) bin="$W/app/bin/speedtest-arm64" ;; *) bin="$W/app/bin/speedtest-amd64" ;; esac
printf 'port_access=false\nport=%s\n' "$BUSY" > "$W/other-settings"
"$bin" -socket "$W/other.sock" -settings "$W/other-settings" -data "$W/other" >/dev/null 2>&1 &
other=$!
sleep 2
check "the other program answers" "$OK" "$(code "http://127.0.0.1:$BUSY$PREFIX/")"
rm -f "$W/err"
check "port in use refused" 1 "$(wizard_port=$BUSY wizard_port_access=false cmd config_callback)"
check "port in use: message" 1 "$(grep -c "^Port $BUSY is already used" "$W/err")"
check "port in use: settings unchanged" "port=$PORT" "$(grep '^port=' "$W/var/settings")"
kill "$other" && wait "$other" 2>/dev/null
other=""

# Update from a version where the browser tab was chosen, with the entry that
# 1.2.1-1 wrote. FygoOS shows no form but runs install_callback too, before
# upgrade_callback: the settings must not change by a single byte.
cat > "$W/entry.tab" <<JSON
{
  ".url": {
    "speedtest.main": {
      "title": "Speedtest",
      "icon": "images/icon_{0}.png",
      "type": "url", "protocol": "http", "port": "$PORT", "url": "/app/speedtest/",
      "allUsers": false,
      "control": { "accessPerm": "readonly" }
    }
  }
}
JSON
same() { cmp -s "$1" "$2" && echo yes || echo no; }
old_settings
cp "$W/var/settings" "$W/settings.old"
cp "$W/entry.tab" "$W/app/ui/config"
check "entry of the old version is a tab" changed "$(entry)"
check "update: install_callback" 0 "$(TRIM_APP_STATUS=UPGRADE cmd install_callback)"
check "update: settings unchanged after install_callback" yes "$(same "$W/settings.old" "$W/var/settings")"
check "update: upgrade_callback" 0 "$(TRIM_APP_STATUS=UPGRADE cmd upgrade_callback)"
check "update: settings unchanged after upgrade_callback" yes "$(same "$W/settings.old" "$W/var/settings")"
check "update: the package's desktop entry is back" window "$(entry)"
sleep 6
check "update: port and External access kept" "$OK" "$(code "http://$lan:$PORT$PREFIX/")"
inode="$(stat -c %i "$W/app/ui/config")"
check "update, window entry: upgrade_callback" 0 "$(TRIM_APP_STATUS=UPGRADE cmd upgrade_callback)"
check "update, window entry: not rewritten" "window $inode" "$(entry) $(stat -c %i "$W/app/ui/config")"
rm "$W/app/ui/config" && cp "$W/entry.tab" "$W/target" && ln -s "$W/target" "$W/app/ui/config"
check "update, symlinked entry: upgrade_callback" 0 "$(TRIM_APP_STATUS=UPGRADE cmd upgrade_callback)"
check "update, symlinked entry: target untouched" yes "$(same "$W/entry.tab" "$W/target")"
rm "$W/app/ui/config" && cp "$W/entry" "$W/app/ui/config"

# An install over the settings kept by an uninstall: the form wins.
check "install over kept settings" 0 "$(TRIM_APP_STATUS=INSTALL wizard_port=$PORT wizard_port_access=false cmd install_callback)"
check "install over kept settings: from the form" "port_access=false port=$PORT " "$(saved)"
rm "$W/var/settings"
check "update without settings: install_callback" 0 "$(TRIM_APP_STATUS=UPGRADE wizard_port=$BUSY cmd install_callback)"
check "update without settings: written" "port_access=false port=$BUSY " "$(saved)"
cp "$W/settings.old" "$W/var/settings"

check stop 0 "$(cmd main stop)"
check "status after stop" 3 "$(cmd main status)"
check "socket removed" no "$([ -e "$W/app/app.sock" ] && echo yes || echo no)"

# Data written by 1.0.0-2 is still read. The runs are far in the past, kept forever.
cat > "$W/share/$SHARE/config.json" <<'JSON'
{
  "provider": "iperf3",
  "iperfServer": "192.0.2.10:5201-5209",
  "schedule": {
    "on": false,
    "every": 720,
    "provider": "both",
    "quietOn": true,
    "quietFrom": 2,
    "quietTo": 6
  },
  "metrics": {
    "on": true,
    "token": "0123456789abcdef"
  },
  "keepDays": 0
}
JSON
cat > "$W/share/$SHARE/results.jsonl" <<'JSON'
{"id":1766250120000,"time":"2025-12-20T18:02:00+01:00","provider":"cloudflare","server":"Paris (CDG)","isp":"Example ISP","ip":"192.0.2.1","down":938200000,"up":612500000,"ping":4.2,"jitter":0.6,"trigger":"manual"}
{"id":1766253720000,"time":"2025-12-20T19:02:00+01:00","provider":"iperf3","server":"192.0.2.10:5201","down":0,"up":0,"ping":0,"jitter":0,"trigger":"auto","error":"download: dial tcp 192.0.2.10:5201: connect: connection refused"}
JSON
cp "$W/share/$SHARE/results.jsonl" "$W/results.before"
check "restart with 1.0.0-2 data" 0 "$(cmd main start)"
sleep 2
get() { curl -s -m 5 --unix-socket "$W/app/app.sock" "http://x$PREFIX/$1"; }
state="$(get api/state)"
for value in '"iperfServer":"192.0.2.10:5201-5209"' '"every":720' '"provider":"both"' '"quietFrom":2' '"keepDays":0' '"token":"hidden"'; do
  check "1.0.0-2 setting $value" yes "$([[ "$state" == *"$value"* ]] && echo yes || echo no)"
done
check "no warning with 1.0.0-2 data" no "$([[ "$state" == *'"warnings"'* ]] && echo yes || echo no)"
check "1.0.0-2 history: 2 tests" 2 "$(get 'api/history?days=0' | grep -o '"id":' | wc -l)"
check "1.0.0-2 history: file unchanged" yes "$(cmp -s "$W/results.before" "$W/share/$SHARE/results.jsonl" && echo yes || echo no)"
check "metrics without the token refused" 401 "$(code "http://127.0.0.1:$PORT/metrics")"
check "metrics with the 1.0.0-2 token" 200 "$(code -H 'Authorization: Bearer 0123456789abcdef' "http://127.0.0.1:$PORT/metrics")"

# A killed server leaves its socket: it must neither block a start nor look
# like a started server.
kill_server() { kill -KILL "$(cat "$W/var/server.pid")"; sleep 1; }
kill_server
check "stale socket present" yes "$([ -S "$W/app/app.sock" ] && echo yes || echo no)"
check "status with a stale socket" 3 "$(cmd main status)"
check "start with a stale socket" 0 "$(cmd main start)"
check "socket answers again" "$OK" "$(sock "http://x$PREFIX/")"
kill_server
mv "$bin" "$W/server" && printf '#!/bin/sh\nexit 1\n' > "$bin" && chmod +x "$bin"
check "stale socket, server that exits: start fails" 1 "$(cmd main start)"
mv -f "$W/server" "$bin"

# A server that lives but never opens its socket, here stuck on a history that
# is a pipe nobody writes to: a failed start leaves nothing behind.
mv "$W/share/$SHARE/results.jsonl" "$W/results.bak" && mkfifo "$W/share/$SHARE/results.jsonl"
bash "$W/pkg/cmd/main" start >/dev/null 2>&1 &
starting=$!
sleep 3
stuck="$(cat "$W/var/server.pid")"
check "server without a socket: running during the start" yes "$([ ! -e "$W/app/app.sock" ] && kill -0 "$stuck" 2>/dev/null && echo yes || echo no)"
wait "$starting"
check "server without a socket: start fails" 1 "$?"
check "server without a socket: stopped" no "$(kill -0 "$stuck" 2>/dev/null && echo yes || echo no)"
check "server without a socket: status" 3 "$(cmd main status)"
rm -f "$W/share/$SHARE/results.jsonl" && mv "$W/results.bak" "$W/share/$SHARE/results.jsonl"

# The path of the shared folder may end with a slash.
r="$(TRIM_DATA_SHARE_PATHS="$W/share/$SHARE/" bash "$W/pkg/cmd/main" start 2>"$W/stderr" >/dev/null; echo $?)"
check "shared folder with a final slash: start" 0 "$r"
check "shared folder with a final slash: no message" 0 "$(grep -c 'shared folder not found' "$W/stderr")"
sleep 2
check "shared folder with a final slash: its history" 2 "$(get 'api/history?days=0' | grep -o '"id":' | wc -l)"
check "stop after it" 0 "$(cmd main stop)"

# Without the shared folder the data goes to the app folder, with a warning.
r="$(TRIM_DATA_SHARE_PATHS="$W/missing/$SHARE" bash "$W/pkg/cmd/main" start 2>"$W/stderr" >/dev/null; echo $?)"
check "start without the shared folder" 0 "$r"
check "shared folder missing: message" 1 "$(grep -c 'shared folder not found' "$W/stderr")"
sleep 2
check "shared folder missing: warning in the app" yes "$([[ "$(get api/state)" == *'"data_fallback"'* ]] && echo yes || echo no)"
check "stop again" 0 "$(cmd main stop)"

# Uninstall. This folder is not in a FygoOS volume, so even "Delete it" must
# refuse to touch it.
uninstall() { wizard_delete_data="$1" bash "$W/pkg/cmd/uninstall_callback" >/dev/null 2>"$W/stderr"; echo $?; }
echo mine > "$W/share/$SHARE/personal.txt"
files() { (cd "$W" && find share var -type f | sort); }
before="$(files)"
check "uninstall, keep the data" 0 "$(uninstall false)"
check "kept: nothing deleted" "" "$(diff <(echo "$before") <(files))"
check "uninstall, delete the data" 0 "$(uninstall true)"
check "folder outside a volume refused" 2 "$(grep -c '^Unexpected data folder, nothing deleted' "$W/stderr")"
check "refused: nothing deleted" "" "$(diff <(echo "$before") <(files))"

if [ "$fails" -eq 0 ]; then echo "All checks passed."; else echo "$fails check(s) failed."; exit 1; fi
