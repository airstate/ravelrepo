#!/bin/sh
# The bug ravel exists to fix: a dev watch over core... must never start
# companion-server (a dependent of core, outside the filter), and core must
# survive two edits. Prints one PASS or FAIL line per check.
#
# Usage, from the host, in a checkout with node_modules installed:
#   sh tools/ravel/scripts/repro-watch-leak.sh ravel
#   sh tools/ravel/scripts/repro-watch-leak.sh turbo   # only while turbo is installed
#
# It replaces the mono container for its run, edits apps/core/src/auth-factory.mts
# from the host (so the edit crosses the bind mount) and restores it.
set -u
mode=${1:-ravel}
checkout=$(cd "$(dirname "$0")/../../.." && pwd -P)
main=$(dirname "$(git -C "$checkout" rev-parse --path-format=absolute --git-common-dir)")
inside=/app${checkout#"$main"}
file=apps/core/src/auth-factory.mts
case $mode in
ravel) command='node_modules/.bin/rav watch dev --filter=@social-square/core...' ;;
turbo) command='node_modules/.bin/turbo watch dev --filter=@social-square/core...' ;;
*) echo "usage: $0 ravel|turbo" >&2; exit 2 ;;
esac

failures=0
check() { # name, condition result (0 = pass), detail
	if [ "$2" -eq 0 ]; then echo "PASS $1 ($3)"; else echo "FAIL $1 ($3)"; failures=$((failures + 1)); fi
}
healthy() {
	for _ in $(seq 1 90); do
		[ "$(curl -s -o /dev/null -w '%{http_code}' localhost:12001/health || true)" = 200 ] && return 0
		sleep 2
	done
	return 1
}
companions() {
	docker exec ravel-leak sh -c 'for p in $(pgrep -f "^node .*start:server"); do readlink /proc/$p/cwd; done' 2>/dev/null | grep -c companion-server
}
cores() {
	docker exec ravel-leak sh -c 'for p in $(pgrep -f "^node dist/cli.mjs start:server$"); do readlink /proc/$p/cwd; done' 2>/dev/null | grep -c 'apps/core$'
}
cleanup() {
	git -C "$checkout" checkout -- "$file"
	docker stop ravel-leak >/dev/null 2>&1
}
trap cleanup EXIT

cd "$main" || exit 3
docker compose stop mono >/dev/null 2>&1
docker compose rm -f mono >/dev/null 2>&1
docker compose run -d --rm --service-ports --name ravel-leak -e RAVEL_CACHE_DIR=/app/.ravel-cache \
	mono sh -c "cd $inside && exec $command" >/dev/null || exit 3

healthy
check "core boots" $? "$mode"
for edit in 1 2; do
	if [ "$edit" = 1 ]; then echo "// leak check" >>"$checkout/$file"; else git -C "$checkout" checkout -- "$file"; fi
	sleep 6
	healthy
	check "core healthy after edit $edit" $? "/health 200"
	count=$(companions)
	[ "$count" -eq 0 ]
	check "companion-server not started after edit $edit" $? "$count running"
	count=$(cores)
	[ "$count" -eq 1 ]
	check "one core server after edit $edit" $? "$count running"
done
count=$(docker logs ravel-leak 2>&1 | grep -c EADDRINUSE)
[ "$count" -eq 0 ]
check "no EADDRINUSE" $? "$count lines"
exit $((failures > 0))
