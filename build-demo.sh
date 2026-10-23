#!/usr/bin/env bash
# Build the demo (a synthetic DSS and the client in one binary) for every
# desktop platform into dist-demo/, to hand to someone with no instance to
# point dku at. Double-clicked, it opens the native window on its own project
# list and serves from a free port; nothing is written outside a temp directory.
#
#   ./build-demo.sh              # all targets
#   ./build-demo.sh windows      # only the targets matching "windows"
#
# Packaging, signing and checksums are build.sh's; this only says what to build.
set -euo pipefail
cd "$(dirname "$0")"
export DKU_PKG=./cmd/dku-demo DKU_APP=dku-demo DKU_OUT=dist-demo
export DKU_LDFLAGS="-X main.standalone=1"
exec ./build.sh "$@"
