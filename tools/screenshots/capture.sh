#!/bin/sh
set -eu

image=$1
mkdir -p "$2" bin/.screenshots
cache=$(cd "$2" && pwd -P)
root=$(pwd -P)
output="$root/bin/.screenshots"
tests='^TestWeb(Screenshots|FontFallback|ViewCreationBrowser)$'

run_container() {
	docker run --rm --init --platform linux/arm64 --user "$(id -u):$(id -g)" \
		--mount "type=bind,src=$root,dst=/work,readonly" \
		--mount "type=bind,src=$cache,dst=/go-cache" \
		-e HOME=/tmp -e GOCACHE=/go-cache/build -e GOMODCACHE=/go-cache/mod -e GOPATH=/go-cache \
		-e KIOKU_REQUIRE_SCREENSHOTS=1 "$@"
}

capture_head() {
	if [ -n "${KIOKU_SCREENSHOT_OUT:-}" ]; then
		mkdir -p "$KIOKU_SCREENSHOT_OUT"
		head_out=$(cd "$KIOKU_SCREENSHOT_OUT" && pwd -P)
	else
		head_out=$(mktemp -d "$output/head.XXXXXX")
	fi
	run_container --mount "type=bind,src=$head_out,dst=/screenshots" -e KIOKU_SCREENSHOT_OUT=/screenshots \
		"$image" go test -v -race -count=1 ./internal/server -run "$tests"
	printf 'Captures: %s\n' "$head_out"
}

if [ "$#" -eq 2 ]; then
	capture_head
	exit
fi

base=$(git rev-parse --verify --end-of-options "$3^{commit}")
harness=internal/server/web_screenshot_test.go
if ! git grep -q -F 'func TestWebScreenshots(' "$base" -- "$harness"; then
	printf 'No screenshot harness at %s; capturing HEAD only.\n' "$base"
	capture_head
	exit
fi

base_dir=$(mktemp -d "${TMPDIR:-/tmp}/kioku-screenshots.XXXXXX")
base_dir=$(cd "$base_dir" && pwd -P)
git worktree add --quiet --detach "$base_dir" "$base"
trap 'git worktree remove "$base_dir" || exit 1' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

out=$(mktemp -d "$output/compare.XXXXXX")
mkdir "$out/base" "$out/head"
set -- --mount "type=bind,src=$base_dir,dst=/base,readonly" \
	--mount "type=bind,src=$out,dst=/screenshots"
mode=capture
if ! git grep -q -F KIOKU_SCREENSHOT_OUT "$base" -- "$harness"; then
	# Legacy revisions capture into their golden directory. Redirect only that
	# path into the report, so the detached checkout stays unmodified.
	mode=legacy
	set -- "$@" --mount "type=bind,src=$out/base,dst=/base/internal/server/testdata/web-screenshots"
fi

run_container "$@" "$image" sh -ec '
	capture() {
		go test -v -race -count=1 ./internal/server -run "$tests" "$@"
	}
	tests=$2
	KIOKU_SCREENSHOT_OUT=/screenshots/head capture
	cd /base
	if [ "$1" = legacy ]; then
		capture -args -update
	else
		KIOKU_SCREENSHOT_OUT=/screenshots/base capture
	fi
	cd /work
	go run -buildvcs=false ./tools/screenshots/diff /screenshots/base /screenshots/head /screenshots/diff
' sh "$mode" "$tests"
printf 'Screenshot diff: %s/diff/index.html\n' "$out"
