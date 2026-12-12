#!/bin/sh
# Builds the npm packages for one version into dist/npm/:
#   ravelrepo/                    the launcher (from npm/)
#   @ravelrepo/<os>-<arch>/       one binary each, installed by os and cpu
# The darwin builds need cgo (FSEvents), so this runs on macOS.
# Usage: scripts/build-npm.sh v0.1.1
set -eu
tag=$1
version=${tag#v}
root=$(cd "$(dirname "$0")/.." && pwd -P)
cd "$root"
[ "$(uname -s)" = Darwin ] || { echo "build-npm: run on macOS (darwin builds need cgo)" >&2; exit 2; }

out=dist/npm
rm -rf "$out"
mkdir -p "$out"
ldflags="-s -w -X github.com/airstate/ravelrepo/internal/cli.Version=$tag"

platform() { # npm-os npm-cpu goarch cgo cc
	dir=$out/@ravelrepo/$1-$2
	mkdir -p "$dir/bin"
	GOWORK=off GOOS=$1 GOARCH=$3 CGO_ENABLED=$4 CC=$5 \
		go build -trimpath -buildvcs=false -ldflags "$ldflags" -o "$dir/bin/ravel" ./cmd/ravel
	cp LICENSE "$dir/"
	node -e '
const [name, os, cpu, version] = process.argv.slice(1);
process.stdout.write(JSON.stringify({
    name, version,
    description: `The ravel binary for ${os} ${cpu}. Install ravelrepo instead.`,
    license: "MIT",
    repository: {type: "git", url: "git+https://github.com/airstate/ravelrepo.git"},
    homepage: "https://github.com/airstate/ravelrepo#readme",
    os: [os], cpu: [cpu],
    files: ["bin/"],
}, null, 4) + "\n");
' "@ravelrepo/$1-$2" "$1" "$2" "$version" >"$dir/package.json"
	printf '# @ravelrepo/%s\n\nThe [ravel](https://github.com/airstate/ravelrepo) binary for %s %s. Install `ravelrepo`, which picks this package for you.\n' "$1-$2" "$1" "$2" >"$dir/README.md"
}
platform darwin arm64 arm64 1 "clang -arch arm64"
platform darwin x64 amd64 1 "clang -arch x86_64"
platform linux arm64 arm64 0 cc
platform linux x64 amd64 0 cc

cp -R npm "$out/ravelrepo"
cp LICENSE "$out/ravelrepo/"
node -e '
const fs = require("node:fs");
const [path, version] = process.argv.slice(1);
const manifest = JSON.parse(fs.readFileSync(path, "utf8"));
const optionalDependencies = Object.fromEntries(Object.keys(manifest.optionalDependencies).map((name) => [name, version]));
fs.writeFileSync(path, JSON.stringify({...manifest, version, optionalDependencies}, null, 4) + "\n");
' "$out/ravelrepo/package.json" "$version"
echo "build-npm: $out holds ravelrepo@$version and 4 platform packages"
