#!/bin/sh
# Release archives (POSIX twin of release-local.ps1): builds the dashboard,
# then pulse-server and pulse-agent for each supported target, packs each
# target with the licence, README and changelog, and writes SHA256SUMS.
# Output goes to dist/. The release workflow runs this too.
#
#   VERSION=1.0.0 scripts/release.sh
set -eu
VERSION=${VERSION:-dev}
cd "$(dirname "$0")/.."
COMMIT=${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || echo unknown)}
PKG=github.com/Christopher-Doyle/PULSE/internal/version
LDFLAGS="-s -w -X $PKG.Version=$VERSION -X $PKG.Commit=$COMMIT"
TARGETS="windows/amd64 linux/amd64 linux/arm64 darwin/arm64"

rm -rf dist
mkdir -p dist
(cd web && npm ci && npm run build)

for t in $TARGETS; do
	os=${t%/*}
	arch=${t#*/}
	ext=""
	[ "$os" = windows ] && ext=.exe
	name="pulse_${VERSION}_${os}_${arch}"
	mkdir -p "dist/$name"
	for cmd in server agent; do
		CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "$LDFLAGS" \
			-o "dist/$name/pulse-$cmd$ext" "./cmd/$cmd"
	done
	cp LICENSE README.md CHANGELOG.md "dist/$name/"
	if [ "$os" = windows ]; then
		(cd dist && zip -qr "$name.zip" "$name")
	else
		tar -C dist -czf "dist/$name.tar.gz" "$name"
	fi
	rm -rf "dist/$name"
done

cd dist
if command -v sha256sum >/dev/null 2>&1; then
	sha256sum pulse_* >SHA256SUMS
else
	shasum -a 256 pulse_* >SHA256SUMS
fi
cat SHA256SUMS
