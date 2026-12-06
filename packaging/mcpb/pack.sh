#!/bin/sh
# Pack a ucr binary as a Claude Desktop extension (.mcpb): a zip with manifest.json and the binary
# under server/. The manifest is validated before it is packed.
#
#   packaging/mcpb/pack.sh <binary> <version> <platform> <output.mcpb>
#     version   semver, for example 0.1.0
#     platform  linux | darwin | win32 (the platform names Claude Desktop uses)
set -eu

binary=${1:?usage: pack.sh <binary> <version> <platform> <output.mcpb>}
version=${2:?missing version}
platform=${3:?missing platform}
out=${4:?missing output}

case "$version" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "pack.sh: the version must be semver (0.1.0), got $version" >&2; exit 2 ;;
esac
case "$platform" in
  linux | darwin) exe=ucr ;;
  win32) exe=ucr.exe ;;
  *) echo "pack.sh: platform must be linux, darwin or win32, got $platform" >&2; exit 2 ;;
esac

here=$(cd "$(dirname "$0")" && pwd)
# Pinned, so a new release of the packer cannot change what is produced.
mcpb="npx -y @anthropic-ai/mcpb@2.1.2"

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir -p "$stage/server"
cp "$binary" "$stage/server/$exe"
chmod +x "$stage/server/$exe"
sed -e "s/@VERSION@/$version/g" -e "s/@PLATFORM@/$platform/g" -e "s/@EXE@/$exe/g" \
  "$here/manifest.json.in" > "$stage/manifest.json"

$mcpb validate "$stage/manifest.json"
$mcpb pack "$stage" "$out"
echo "packed $out ($platform, $version)"
