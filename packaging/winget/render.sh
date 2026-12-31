#!/bin/sh
# Render the winget manifests for a release. The zip for the tag must already be on GitHub.
#
#   packaging/winget/render.sh v0.1.0            # writes manifests/z/zippy1981/ucr/0.1.0/
#   packaging/winget/render.sh v0.1.0 some/dir  # writes to some/dir
#
# The SHA-256 is computed from the published zip, so the manifests match the file that users
# download. Needs curl and sha256sum (Linux, macOS with coreutils). See README.md for the rest.
# UCR_WINGET_ZIP=/path/to/zip renders from a local file instead, for testing the templates.
set -eu

tag=${1:?usage: render.sh vX.Y.Z [outdir]}
case "$tag" in
  v[0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "render.sh: the tag must look like v0.1.0, got $tag" >&2; exit 2 ;;
esac
version=${tag#v}
here=$(cd "$(dirname "$0")" && pwd)
out=${2:-manifests/z/zippy1981/ucr/$version}
url="https://github.com/zippy1981/ucrecords-go/releases/download/$tag/ucr-$tag-windows-x86_64.zip"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
if [ -n "${UCR_WINGET_ZIP:-}" ]; then
  # For testing the templates: use a zip that is already on disk instead of the release.
  cp "$UCR_WINGET_ZIP" "$tmp/ucr.zip"
else
  curl -fsSL -o "$tmp/ucr.zip" "$url"
fi
sha=$(sha256sum "$tmp/ucr.zip" | cut -d' ' -f1 | tr 'a-f' 'A-F')

mkdir -p "$out"
for t in "$here"/templates/*.in; do
  name=$(basename "$t" .in)
  sed -e "s/@VERSION@/$version/g" -e "s/@TAG@/$tag/g" -e "s/@SHA256@/$sha/g" "$t" > "$out/$name"
done
echo "wrote $(ls "$out" | wc -l | tr -d ' ') manifests to $out (zip sha256 $sha)"
