#!/usr/bin/env bash
# Reproducible Linux amd64 package; no frontend toolchain or generated assets.
set -euo pipefail
export LC_ALL=C TZ=UTC
umask 022
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.."

exact_toolchain=false
for arg in "$@"; do
  case "$arg" in
    --exact-toolchain) exact_toolchain=true ;;
    *) printf 'Usage: bash scripts/build.sh [--exact-toolchain]\n' >&2; exit 2 ;;
  esac
done

# Ignore user/workspace build flags and automatic toolchain selection.
export GOENV=off GOWORK=off GOTOOLCHAIN=local GOFLAGS= GOEXPERIMENT= GOFIPS140=off
export GOOS=linux GOARCH=amd64 GOAMD64=v1 CGO_ENABLED=0
expected="go$(cat .go-version)"
actual=$(go env GOVERSION)
if [[ "$exact_toolchain" == true && "$actual" != "$expected" ]]; then
  printf 'Build requires %s on PATH; found %s. See docs/build.md.\n' "$expected" "$actual" >&2
  exit 1
fi
IFS=. read -r minimum_major minimum_minor minimum_patch <<< "${expected#go}"
if [[ ! "$actual" =~ ^go([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] ||
   [[ "${BASH_REMATCH[1]}" != "$minimum_major" || "${BASH_REMATCH[2]}" != "$minimum_minor" ]] ||
   (( 10#${BASH_REMATCH[3]} < 10#$minimum_patch )); then
  printf 'Build requires %s or a newer patch in Go %s.%s on PATH; found %s. See docs/build.md.\n' \
    "$expected" "$minimum_major" "$minimum_minor" "$actual" >&2
  exit 1
fi

# Downloads use go.sum; compile in readonly module mode. Refuse modified inputs.
module_hash=$(sha256sum go.mod go.sum)
go mod download
go mod verify
[[ "$(sha256sum go.mod go.sum)" == "$module_hash" ]] || {
  printf 'Module inputs changed; restore/review go.mod and go.sum before building.\n' >&2
  exit 1
}
sha256sum --check scripts/assets.sha256

mkdir -p bin
stage=$(mktemp -d bin/.package-XXXXXX)
trap 'rm -rf -- "$stage"' EXIT
package="$stage/ldm-linux-amd64"
mkdir -p "$package/docs" "$package/web/vendor"
go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= \
  -o "$package/ldm" ./cmd/ldm
cp README.md go.mod go.sum .go-version "$package/"
cp -R docs/. "$package/docs/"
cp web/vendor/README.md web/vendor/dagre-LICENSE web/vendor/graphlib-LICENSE "$package/web/vendor/"
cp scripts/assets.sha256 "$package/ASSETS.sha256"
{
  printf 'Toolchain: %s\nTarget: linux/amd64, GOAMD64=v1, CGO_ENABLED=0\n' "$actual"
  printf 'Build: go build -mod=readonly -trimpath -buildvcs=false -ldflags=-buildid= -o ldm ./cmd/ldm\n'
  printf 'VCS metadata and build ID omitted; verify the source revision separately.\n\n'
  # Read from inside the package so the printed binary path is stable.
  (cd "$package" && go version -m ldm)
} > "$package/BUILDINFO.txt"
# Normalize modes, order, ownership, times and gzip header for identical archives.
find "$package" -type d -exec chmod 755 {} +
find "$package" -type f -exec chmod 644 {} +
chmod 755 "$package/ldm"
(cd "$package" && find . -type f ! -name SHA256SUMS -print0 | sort -z | xargs -0 sha256sum > SHA256SUMS)
chmod 644 "$package/SHA256SUMS"
tar --sort=name --mtime=@0 --owner=0 --group=0 --numeric-owner --format=gnu \
  -C "$stage" -cf - ldm-linux-amd64 | gzip -n > "$stage/ldm-linux-amd64.tar.gz"
install -m 755 "$package/ldm" bin/ldm
mv "$stage/ldm-linux-amd64.tar.gz" bin/ldm-linux-amd64.tar.gz
sha256sum bin/ldm bin/ldm-linux-amd64.tar.gz
