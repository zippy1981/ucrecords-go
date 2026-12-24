#!/bin/sh
# Build ucr-embed from the pinned llama.cpp commit.
#
#   helper/ucr-embed/build.sh <output folder>
#
# Writes to the output folder: ucr-embed (ucr-embed.exe on Windows), THIRD-PARTY-LICENSES.txt, and
# ucr-embed.cdx.json, an SBOM of what is compiled in (a scanner cannot see that in a C++ binary).
# Needs git, CMake and a C++ compiler; on Linux, the static C and C++ libraries too. The source and
# the build stay in UCR_EMBED_WORK (default: helper/ucr-embed/.work, ignored by git).
set -eu

out=${1:?usage: build.sh <output folder>}
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=${UCR_EMBED_WORK:-$here/.work}
. "$here/llama.cpp.version"

src=$work/llama.cpp
mkdir -p "$src"
if [ "$(git -C "$src" rev-parse --verify -q HEAD 2>/dev/null || true)" != "$LLAMA_CPP_COMMIT" ] ||
  [ ! -e "$src/.git" ]; then
  git init -q "$src"
  git -C "$src" fetch -q --depth 1 https://github.com/ggml-org/llama.cpp "$LLAMA_CPP_COMMIT"
  git -C "$src" -c advice.detachedHead=false checkout -q --force FETCH_HEAD
fi
[ "$(git -C "$src" rev-parse HEAD)" = "$LLAMA_CPP_COMMIT" ] || { echo "build.sh: wrong commit" >&2; exit 1; }

cmake -S "$here" -B "$work/build" -DCMAKE_BUILD_TYPE=Release -DLLAMA_CPP_DIR="$src"
cmake --build "$work/build" --config Release --target ucr-embed --parallel "${UCR_EMBED_JOBS:-4}"

exe=
for candidate in "$work/build/bin/ucr-embed" "$work/build/bin/ucr-embed.exe" "$work/build/bin/Release/ucr-embed.exe"; do
  if [ -f "$candidate" ]; then exe=$candidate; fi
done
[ -n "$exe" ] || { echo "build.sh: the build made no ucr-embed" >&2; exit 1; }
cp "$exe" "$out/"
case "$exe" in *.exe) ;; *) strip "$out/ucr-embed" ;; esac

{
  echo "ucr-embed contains the software below."
  printf '\n==== llama.cpp and ggml (%s, %s) ====\n\n' "$LLAMA_CPP_TAG" "$LLAMA_CPP_COMMIT"
  cat "$src/LICENSE"
  printf '\n==== JSON for Modern C++ ====\n\n'
  cat "$src/licenses/LICENSE-jsonhpp"
} > "$out/THIRD-PARTY-LICENSES.txt"

json_part() { sed -n "s/^#define NLOHMANN_JSON_VERSION_$1 \\([0-9]*\\).*/\\1/p" "$src/vendor/nlohmann/json.hpp" | head -n 1; }
json_version=$(json_part MAJOR).$(json_part MINOR).$(json_part PATCH)
case "$json_version" in [0-9]*.[0-9]*.[0-9]*) ;; *) echo "build.sh: no JSON library version" >&2; exit 1 ;; esac
cat > "$out/ucr-embed.cdx.json" <<EOF
{
  "bomFormat": "CycloneDX",
  "specVersion": "1.5",
  "version": 1,
  "metadata": {"component": {"type": "application", "name": "ucr-embed"}},
  "components": [
    {
      "type": "library", "name": "llama.cpp", "version": "$LLAMA_CPP_TAG",
      "purl": "pkg:github/ggml-org/llama.cpp@$LLAMA_CPP_COMMIT",
      "licenses": [{"license": {"id": "MIT"}}]
    },
    {
      "type": "library", "name": "nlohmann-json", "version": "$json_version",
      "purl": "pkg:github/nlohmann/json@v$json_version",
      "licenses": [{"license": {"id": "MIT"}}]
    }
  ]
}
EOF
echo "built $out/$(basename "$exe") from llama.cpp $LLAMA_CPP_TAG"
