#!/bin/sh
# Runs the pinned ravel, installing it with `go install` on first use.
# Change `version` to upgrade every checkout at once.
set -eu
version=v0.1.0
module=github.com/airstate/ravelrepo

script=$0
while [ -L "$script" ]; do
	target=$(readlink "$script")
	case $target in
	/*) script=$target ;;
	*) script=$(dirname "$script")/$target ;;
	esac
done
script_dir=$(cd "$(dirname "$script")" && pwd -P)

# A login shell can reset PATH and lose Go; the official install lives here.
if ! command -v go >/dev/null 2>&1 && [ -x /usr/local/go/bin/go ]; then
	PATH=/usr/local/go/bin:$PATH
fi
if ! command -v go >/dev/null 2>&1; then
	echo "ravel: go is not on PATH; ravel $version installs with Go 1.26 or newer (https://go.dev/dl)" >&2
	exit 3
fi

# One binary per version and platform, shared by the main checkout and its
# worktrees: RAVEL_CACHE_DIR, else the main checkout's .ravel-cache.
if [ -n "${RAVEL_CACHE_DIR:-}" ]; then
	bin_root=$RAVEL_CACHE_DIR/bin
elif common=$(git -C "$script_dir" rev-parse --path-format=absolute --git-common-dir 2>/dev/null) && [ "$(basename "$common")" = .git ]; then
	bin_root=$(dirname "$common")/.ravel-cache/bin
else
	bin_root=$script_dir/.ravel-bin
fi
platform=$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m)
binary=$bin_root/$version-$platform/ravel

if [ ! -x "$binary" ]; then
	echo "ravel: installing $module $version (once per version)" >&2
	staging=$bin_root/.staging.$$
	rm -rf "$staging"
	mkdir -p "$staging" "$(dirname "$binary")"
	cgo=0
	[ "$(uname -s)" = Darwin ] && cgo=1 # FSEvents is a C API
	if ! (cd "$staging" && GOBIN="$staging" GOWORK=off GOFLAGS= CGO_ENABLED=$cgo go install -trimpath "$module/cmd/ravel@$version"); then
		rm -rf "$staging"
		echo "ravel: go install failed; see the go output above" >&2
		exit 3
	fi
	# Concurrent first runs each install; the rename keeps whichever lands
	# last, and every copy is built from the same version.
	mv -f "$staging/ravel" "$binary"
	rm -rf "$staging"
fi

exec "$binary" "$@"
