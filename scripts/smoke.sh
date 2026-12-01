#!/usr/bin/env bash
# Smoke-test an installed droids-mem binary.
#
#   scripts/smoke.sh BINARY vX.Y.Z
#
# Proves one installed copy runs and is the right build. Behaviour is covered by
# the e2e suite, which staging runs against the same artifact.
set -euo pipefail

bin=$1 tag=$2
work=$(mktemp -d)
trap 'rm -rf "${work:?}"' EXIT
export DROIDS_MEM_HOME="$work/home" DROIDS_MEM_DB="$work/home/mem.db"
mkdir -p "$work/home" "$work/repo/pkg"

# expect NAME NEEDLE: stdin must contain NEEDLE.
expect() {
	local got
	got=$(cat)
	[[ "$got" == *"$2"* ]] || { echo "smoke: $1: expected '$2', got: $got" >&2; exit 1; }
	echo "ok $1"
}

[ "$("$bin" --version)" = "droids-mem version $tag" ] || { echo "smoke: $("$bin" --version) is not $tag" >&2; exit 1; }
echo "ok version"

saved=$("$bin" save --task-type smoke --kind task_pattern --title "Smoke title" \
	--what "smoke what" --learned "zephyr lesson" --tags "smoke")
expect save '"status":"saved"' <<<"$saved"
id=$(sed -nE 's/.*"id":"(mem_[0-9A-Z]+)".*/\1/p' <<<"$saved")
"$bin" search --query zephyr --task-type smoke | expect search "$id"
"$bin" context --task-type smoke | expect context "$id"
"$bin" get --id "$id" | expect get "zephyr lesson"

printf 'def greet(name):\n    return name\n' >"$work/repo/pkg/hello.py"
"$bin" graph index --repo "$work/repo" | expect graph-index '"symbols":1'
"$bin" graph package pkg --repo "$work/repo" | expect graph-package "pkg.hello:greet"

rpc=$(printf '%s\n' \
	'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"smoke","version":"0"}}}' \
	'{"jsonrpc":"2.0","method":"notifications/initialized"}' \
	'{"jsonrpc":"2.0","id":2,"method":"tools/list"}' | "$bin" serve --stdio 2>/dev/null)
expect mcp-initialize '"serverInfo"' <<<"$rpc"
for tool in mem_save mem_search mem_context mem_get mem_corpus graph_symbol graph_package graph_build_wait; do
	expect "mcp-$tool" "\"name\":\"$tool\"" <<<"$rpc"
done
