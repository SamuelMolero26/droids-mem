#!/usr/bin/env bash
# Fuzz the TUI or the graph web UI of a built droids-mem binary with Bombadil.
#
#   BOMBADIL=/path/to/bombadil test/fuzz/run.sh tui|web BINARY SECONDS OUT_DIR
#
# The fuzzer presses the share keys, which run git and `gh repo create`. Nothing
# here may reach the caller's credentials or the network: the environment is
# rebuilt from scratch, gh is a stub, and git may only use file:// remotes.
set -euo pipefail

mode=$1 bin=$2 budget=$3 out=$4
: "${BOMBADIL:?path to the bombadil binary}"
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$(dirname "$bin")" && pwd)/$(basename "$bin")
mkdir -p "$out" && out=$(cd "$out" && pwd)
rm -f "${out:?}/$mode".{log,trace,stderr} "${out:?}/report-$mode".{html,md}
work=$(cd "$(mktemp -d)" && pwd -P)
port=$((20000 + RANDOM % 20000))
gobin=$(dirname "$(command -v go || echo /usr/bin/go)")

stop() {
	if [ -s "$work/home/mcp.pid" ]; then kill "$(tr -dc 0-9 <"$work/home/mcp.pid")" 2>/dev/null || true; fi
	rm -rf "${work:?}" 2>/dev/null || true
}
trap stop EXIT

mkdir -p "$work/bin" "$work/tmp" "$work/seed" "$work/cwd"
printf '#!/bin/sh\nexit 1\n' >"$work/bin/gh"
cp "$work/bin/gh" "$work/bin/ssh"
cp "$work/bin/gh" "$work/bin/open"
cp "$work/bin/gh" "$work/bin/xdg-open"
chmod +x "$work/bin/"*

box() {
	(cd "$work/cwd" && env -i PATH="$work/bin:$gobin:/usr/bin:/bin" HOME="$work" TMPDIR="$work/tmp" \
		LANG=C.UTF-8 LC_ALL=C.UTF-8 TERM=xterm-256color COLORTERM=truecolor \
		GIT_ALLOW_PROTOCOL=file GIT_CONFIG_NOSYSTEM=1 GIT_TERMINAL_PROMPT=0 GOFLAGS=-mod=mod GOTOOLCHAIN=local GOPROXY=off \
		GIT_AUTHOR_NAME=fuzz GIT_AUTHOR_EMAIL=fuzz@invalid GIT_COMMITTER_NAME=fuzz GIT_COMMITTER_EMAIL=fuzz@invalid \
		DROIDS_MEM_HOME="$work/home" DROIDS_MEM_DB="$work/home/mem.db" DROIDS_MEM_MCP_ADDR="127.0.0.1:$port" "$@")
}
fail() {
	echo "FAIL $mode: $1 (log and trace in $out)" >&2
	# The report must never hide the failure it describes.
	FUZZ_URL=${url:-} python3 -I "$here/report.py" "$mode" "$out" "$1" && cat "$out/report-$mode.md" || echo "report failed" >&2
	exit 1
}

# A bad spec crashes the fuzzer itself; do not blame the UI for it.
why() {
	grep -A1 'panicked at lib/bombadil' "$1" >&2 && echo "crashed Bombadil, check the spec" || echo "violated a property"
}

seed_memories() {
	kinds=(task_pattern error_resolution user_rule session_summary)
	long=$(printf 'wrap%.0s ' $(seq 1 35))
	for i in $(seq 1 40); do
		title="Memory $i topic$i"
		case $((i % 8)) in
		1) title="日本語 $i 漢字 topic$i" ;;
		2) title="emoji 👩‍👩‍👧 🇦🇷 $i" ;;
		3) title="rtl שלום مرحبا $i" ;;
		4) title="t$i $long" ;;
		5) title="quote \"$i\" \`code\` %s \\n" ;;
		esac
		scope=personal
		[ $((i % 5)) -eq 0 ] && scope=shared
		# task0-3 hold several memories; task4-19 hold one each, so the project
		# picker has to scroll and one delete can empty the filtered project.
		project=task$((i % (i > 20 ? 20 : 4)))
		box "$bin" save --task-type "$project" --kind "${kinds[$((i % 4))]}" --scope "$scope" \
			--title "$title" --what "what$i alpha$i beta$i" --learned "learned$i gamma$i delta$i epsilon$i" \
			--tags "tag$i" >/dev/null
	done
}

fuzz_tui() {
	mkdir -p "$work/home"
	seed_memories
	# A fresh cached answer keeps the update banner from calling GitHub.
	printf '{"latest":"v0.0.1","checked_at":"%s"}' "$(date -u +%Y-%m-%dT%H:%M:%SZ)" >"$work/home/update_check"
	printf '%s' "$work/pool" >"$work/home/share_repo"
	mv "$work/home" "$work/seed/home"
	box "$bin" --version
	sizes=("30 90" "40 120" "24 80" "60 200" "10 30" "50 160" "35 95")
	end=$((SECONDS + budget)) n=0
	while [ "$SECONDS" -lt "$end" ]; do
		rm -rf "${work:?}/home" "${work:?}/pool" "${work:?}/pool.git" "${work:?}/cwd"
		mkdir -p "$work/cwd"
		cp -R "$work/seed/home" "$work/home"
		box git init -q --bare -b main "$work/pool.git"
		box git init -q -b main "$work/pool"
		box git -C "$work/pool" remote add origin "file://$work/pool.git"
		box git -C "$work/pool" commit -q --allow-empty -m seed
		box git -C "$work/pool" push -q -u origin main
		before=$(box "$bin" doctor | sed -E 's/.*"total_rows":([0-9]+).*/\1/')
		read -r rows cols <<<"${sizes[$((n % ${#sizes[@]}))]}"
		rc=0
		box "$BOMBADIL" terminal test --specification "$here/tui.ts" --exit-on-violation --time-limit 20s \
			--rows "$rows" --columns "$cols" --output-path-overwrite --output-path "$out/tui.trace" \
			sh -c "exec \"\$0\" tui 2>\"\$1\"" "$bin" "$out/tui.stderr" >"$out/tui.log" 2>&1 || rc=$?
		[ "$rc" -eq 0 ] || fail "run $n (${rows}x$cols) $(why "$out/tui.log"), exit $rc"
		doc=$(box "$bin" doctor) || fail "run $n: doctor failed"
		case $doc in *'"integrity_ok":true'*'"rebuilt":false'*) ;; *) fail "run $n: $doc" ;; esac
		after=$(sed -E 's/.*"total_rows":([0-9]+).*/\1/' <<<"$doc")
		[ "$after" -le "$before" ] || fail "run $n: rows grew $before -> $after"
		box git -C "$work/pool.git" fsck --strict >/dev/null 2>&1 || fail "run $n: pool is corrupt"
		n=$((n + 1))
	done
	echo "OK tui: $n runs, last run $before -> $after rows"
}

fuzz_web() {
	repo=$work/repo
	mkdir -p "$repo/py" "$work/home"
	box git init -q "$repo"
	printf 'module example.com/fuzz\n\ngo 1.21\n' >"$repo/go.mod"
	{
		printf 'package fuzz\n\n// Hub <img src=x onerror="window.__xss=1"> <script>window.__xss=1</script>\nfunc Hub() {}\n\n'
		for i in $(seq 1 120); do printf '// F%d calls Hub & "quotes" </p>.\nfunc F%d() { Hub() }\n\n' "$i" "$i"; done
	} >"$repo/fuzz.go"
	printf 'def greet(name):\n    return name\n\ndef main():\n    return greet("x")\n' >"$repo/py/app.py"
	printf 'export function 日本(a: string) { return a }\nexport class Box { open() { return 日本("x") } }\n' >"$repo/app.ts"
	url=$(box "$bin" graph ui --no-open --repo "$repo" | sed -nE 's/.*"url":"([^"]+)".*/\1/p')
	[ -n "$url" ] || fail "graph ui printed no url"
	rc=0
	box "$BOMBADIL" browser test --headless --exit-on-violation --time-limit "${budget}s" \
		--output-path-overwrite --output-path "$out/web.trace" "$url" "$here/web.ts" >"$out/web.raw" 2>&1 || rc=$?
	sed -E 's/k=v1\.[A-Za-z0-9._-]+/k=REDACTED/g' "$out/web.raw" >"$out/web.log" && rm "$out/web.raw"
	[ "$rc" -eq 0 ] || fail "$(why "$out/web.log"), exit $rc"
	kill -0 "$(tr -dc 0-9 <"$work/home/mcp.pid")" || fail "daemon died"
	echo "OK web: ${budget}s"
}

"fuzz_$mode"
