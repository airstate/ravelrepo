#!/bin/sh
# Runs ravel, building it first when no binary matches the current sources.
# A first build downloads modules into Go's module cache, verified by go.sum.
# The binary is keyed by the sources, the Go version and the platform, so
# every checkout at the same ravel source shares one build.
set -eu

script=$0
while [ -L "$script" ]; do
	target=$(readlink "$script")
	case $target in
	/*) script=$target ;;
	*) script=$(dirname "$script")/$target ;;
	esac
done
source_dir=$(cd "$(dirname "$script")/.." && pwd -P)

# A login shell can reset PATH and lose Go; the official install lives here.
if ! command -v go >/dev/null 2>&1 && [ -x /usr/local/go/bin/go ]; then
	PATH=/usr/local/go/bin:$PATH
fi
if ! command -v go >/dev/null 2>&1; then
	echo "ravel: go is not on PATH; ravel builds from source with Go $(sed -n 's/^go //p' "$source_dir/go.mod") or newer (https://go.dev/dl)" >&2
	exit 3
fi

key=$(
	cd "$source_dir"
	sources=$(find cmd internal -type f -name '*.go' ! -name '*_test.go' | LC_ALL=C sort)
	{
		echo "$sources"
		echo "$sources" | xargs cat
		cat go.mod go.sum
		go env GOVERSION
		uname -sm
	} | cksum | awk '{ print $1 "-" $2 }'
)

if [ -n "${RAVEL_CACHE_DIR:-}" ]; then
	bin_root=$RAVEL_CACHE_DIR/bin
elif common=$(git -C "$source_dir" rev-parse --path-format=absolute --git-common-dir 2>/dev/null) && [ "$(basename "$common")" = .git ]; then
	bin_root=$(dirname "$common")/.ravel-cache/bin
else
	bin_root=$source_dir/.bin
fi
binary=$bin_root/$key/ravel

if [ ! -x "$binary" ]; then
	mkdir -p "$bin_root/$key"
	echo "ravel: building $key (once per ravel source)" >&2
	temporary=$bin_root/$key/ravel.$$.tmp
	cgo=0
	[ "$(uname -s)" = Darwin ] && cgo=1 # FSEvents is a C API
	if ! (cd "$source_dir" && GOWORK=off GOFLAGS= CGO_ENABLED=$cgo go build -mod=readonly -buildvcs=false -trimpath \
		-ldflags "-s -w -X github.com/social-square/ravel/internal/cli.Version=$key" -o "$temporary" ./cmd/ravel); then
		rm -f "$temporary"
		echo "ravel: the build failed; see the go output above" >&2
		exit 3
	fi
	# Concurrent first runs each build; the rename keeps whichever lands last,
	# and every copy is identical.
	mv -f "$temporary" "$binary"
fi

exec "$binary" "$@"
