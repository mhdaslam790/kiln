#!/usr/bin/env bash
# Prepares the project the README demo runs in: builds kiln from this checkout,
# then creates a small app with one model and its first migration applied.
# Used by demo.tape (vhs scripts/demo/demo.tape), not meant to be run alone.
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
dir=${TMPDIR:-/tmp}/kiln-demo
rm -rf "$dir" && mkdir -p "$dir/bin" "$dir/todo"
(cd "$repo" && go build -o "$dir/bin/kiln" .)
export PATH="$dir/bin:$PATH"

cd "$dir/todo"
go mod init example.com/todo >/dev/null 2>&1
kiln init --dialect sqlite >/dev/null
go mod edit -replace "github.com/mhdaslam790/kiln=$repo"
go get github.com/mhdaslam790/kiln modernc.org/sqlite >/dev/null 2>&1
kiln create Todo title:string done:bool >/dev/null
kiln migrate up >/dev/null
