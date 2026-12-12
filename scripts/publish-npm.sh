#!/bin/sh
# Publishes what scripts/build-npm.sh built: the four platform packages first,
# then ravelrepo, which depends on them. A version already on the registry is
# skipped, so a failed run can simply run again. Extra arguments go to every
# `npm publish` (for example --otp=123456 or --provenance).
set -eu
root=$(cd "$(dirname "$0")/.." && pwd -P)
out=$root/dist/npm
[ -d "$out/ravelrepo" ] || { echo "publish-npm: run scripts/build-npm.sh first" >&2; exit 2; }

publish() {
	dir=$1
	shift
	name=$(node -p 'require(process.argv[1]).name' "$dir/package.json")
	version=$(node -p 'require(process.argv[1]).version' "$dir/package.json")
	if npm view "$name@$version" version >/dev/null 2>&1; then
		echo "publish-npm: $name@$version is already published"
		return
	fi
	echo "publish-npm: publishing $name@$version"
	(cd "$dir" && npm publish --access public "$@")
}

for dir in "$out"/@ravelrepo/*; do
	publish "$dir" "$@"
done
publish "$out/ravelrepo" "$@"
