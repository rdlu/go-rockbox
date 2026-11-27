#!/usr/bin/env bash
# build-oracle.sh - Build Rockbox's PC database tool (tools/database), the
# reference implementation the golden tests are generated with.
#
# Usage: scripts/build-oracle.sh <rockbox-source-tree> <build-dir> [target]
#   target defaults to hibyr1; any Rockbox target name works.
# Prints the path of the built binary.
set -eu
src=$(realpath "${1:?rockbox source tree}")
out=${2:?build directory}
target=${3:-hibyr1}
mkdir -p "$out"
cd "$out"
"$src/tools/configure" --target="$target" --type=D >configure.log 2>&1
make -j"$(nproc)" >make.log 2>&1
realpath database.*
