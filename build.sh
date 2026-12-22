#!/bin/bash
# Build speedtest.fpk:
#   1. test and compile the server for arm64 and amd64,
#   2. pack with fnpack, then fix file modes (fnpack on Windows packs scripts
#      as 0666).
#   FNPACK=/path/to/fnpack ./build.sh
# Needs Go, fnpack and Python 3 (python3 or python).
set -e
cd "$(dirname "$0")"
FNPACK="${FNPACK:-fnpack}"

# On Windows python3 may be a stub that only opens the Store: run it to know.
PYTHON=""
for p in python3 python; do
  if "$p" -c "import sys; sys.exit(sys.version_info < (3, 9))" >/dev/null 2>&1; then PYTHON="$p"; break; fi
done
[ -n "$PYTHON" ] || { echo "Python 3.9 or later is needed." >&2; exit 1; }

rm -rf package/app/bin
mkdir -p package/app/bin
(cd src && GOOS=linux go vet ./... && go test ./...)
for arch in arm64 amd64; do
  (cd src && CGO_ENABLED=0 GOOS=linux GOARCH=$arch \
    go build -trimpath -ldflags="-s -w" -o "../package/app/bin/speedtest-$arch" .)
done

(cd package && "$FNPACK" build --nosign)
mkdir -p dist
mv package/*.fpk dist/speedtest.fpk
"$PYTHON" -I tools/fixperms.py dist/speedtest.fpk
echo "Built dist/speedtest.fpk ($(sed -n 's/^version=//p' package/manifest))"
