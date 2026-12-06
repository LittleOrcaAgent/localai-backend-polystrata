#!/bin/sh
# Build the PolyStrata backend image for LocalAI.
#
#   ./build.sh                 build the image
#   ./build.sh --load          build it and unpack it into the LocalAI backend volume
#   ./build.sh --ctx-only      assemble the build context and stop
#
# Roots, all overridable: POLYSTRATA_SRC (source tree), POLYSTRATA_ENGINE (the
# engine package folder), POLYSTRATA_BACKEND (the Go backend).  The image root is
# the backend folder LocalAI expects: run.sh, polystrata-backend, app/, python/.
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
root=$(CDPATH= cd -- "$here/../.." && pwd -P)

src=${POLYSTRATA_SRC:-$root/cache/src}
engine_pkg=${POLYSTRATA_ENGINE:-$root/cache/engine}
backend=${POLYSTRATA_BACKEND:-$root/backend}
pbs=${POLYSTRATA_PBS:-$root/cache/pbs/cpython.tar.gz}
image=${POLYSTRATA_IMAGE:-localhost/polystrata-backend}
tag=${POLYSTRATA_TAG:-dev}
version=${POLYSTRATA_VERSION:-v0.2.20-poly.9}
engine_id=${POLYSTRATA_ENGINE_ID:-6a6e023b1970c1e2}

ctx=""; load=""; ctxonly=""
while [ $# -gt 0 ]; do
  case "$1" in
    --load) load=1; shift ;;
    --ctx-only) ctxonly=1; shift ;;
    --ctx) ctx=$2; shift 2 ;;
    -h|--help) sed -n '2,12p' "$0"; exit 0 ;;
    *) echo "build.sh: unknown option $1" >&2; exit 2 ;;
  esac
done

[ -f "$src/terminal/setup.py" ] || { echo "build.sh: $src is not a PolyStrata tree (no terminal/setup.py)" >&2; exit 2; }
[ -f "$src/engine/CMakeLists.txt" ] || { echo "build.sh: $src has no engine sources (setup.py fingerprints them)" >&2; exit 2; }
[ -f "$pbs" ] || { echo "build.sh: no $pbs (the pinned standalone CPython)" >&2; exit 2; }
[ -x "$backend/polystrata-backend" ] || { echo "build.sh: no $backend/polystrata-backend (build the Go backend first)" >&2; exit 2; }

[ -n "$ctx" ] || ctx=$here/.ctx
trap 'echo "context: $ctx"' EXIT

echo "context: $ctx"
# The app tree is rebuilt from scratch every run: cp -a into a folder that is
# already there nests the source inside it (app/terminal/terminal), which leaves
# the previous build's tree at the top level and ships the wrong one.
rm -rf "$ctx/app"
mkdir -p "$ctx/pbs" "$ctx/app"

cp "$pbs" "$ctx/pbs/cpython.tar.gz"
cp "$here/Dockerfile" "$here/seed-pip.py" "$ctx/"
cp "$backend/run.sh" "$backend/polystrata-backend" "$ctx/"

# The tree setup.py drives, plus the engine sources it fingerprints.  docs,
# tests and the other languages' READMEs are not part of it.
cp -a "$src/terminal" "$ctx/app/terminal"
cp -a "$src/engine" "$ctx/app/engine"
rm -rf "$ctx/app/terminal/__pycache__" "$ctx/app/terminal/engine-poly"
find "$ctx/app" -name '__pycache__' -prune -exec rm -rf {} + 2>/dev/null || true
find "$ctx/app" -name '*.pyc' -delete 2>/dev/null || true

if [ -d "$engine_pkg" ]; then
  mkdir -p "$ctx/app/terminal/engine-poly"
  cp -a "$engine_pkg/." "$ctx/app/terminal/engine-poly/"
else
  echo "build.sh: no engine package at $engine_pkg" >&2; exit 2
fi
chmod 0755 "$ctx/app/terminal/engine-poly/strata-poly" "$ctx/app/terminal/engine-poly/strata-vision"
cp "$src/LICENSE" "$ctx/app/LICENSE" 2>/dev/null || cp "$ctx/app/terminal/../LICENSE" "$ctx/app/LICENSE" 2>/dev/null || true

echo "source: $src"
echo "engine: $engine_pkg ($(du -sh "$ctx/app/terminal/engine-poly" | cut -f1))"
echo "app:    $(du -sh "$ctx/app" | cut -f1)"
echo "python: $(du -sh "$ctx/pbs/cpython.tar.gz" | cut -f1) compressed"
[ -n "$ctxonly" ] && { echo "context assembled: $ctx"; exit 0; }

echo "building $image:$tag"
# POLYSTRATA_BUILD_OPTS is unquoted on purpose: empty must add no argument at all,
# because podman takes the context as its only positional argument.
# shellcheck disable=SC2086
if ! podman build --format docker -f "$ctx/Dockerfile" \
  --build-arg "POLYSTRATA_VERSION=$version" \
  --build-arg "POLYSTRATA_ENGINE=$engine_id" \
  -t "$image:$tag" ${POLYSTRATA_BUILD_OPTS:-} "$ctx" > "$ctx/build.log" 2>&1; then
  tail -40 "$ctx/build.log" >&2
  echo "build.sh: podman build failed (full log: $ctx/build.log)" >&2
  exit 1
fi
tail -5 "$ctx/build.log"

podman image inspect "$image:$tag" --format 'built {{.RepoTags}} {{.Size}} bytes'

if [ "$load" = 1 ]; then
  dest=${POLYSTRATA_BACKEND_DIR:-}
  if [ -z "$dest" ]; then
    dest=$(podman volume inspect localai_backends --format '{{.Mountpoint}}')/polystrata
  fi
  echo "unpacking into $dest"
  cid=$(podman create "$image:$tag")
  rm -rf "$dest.new" && mkdir -p "$dest.new"
  podman cp "$cid:/." "$dest.new/"
  podman rm "$cid" >/dev/null
  chmod -R a+rX "$dest.new"
  echo "staged in $dest.new (the swap is a separate step)"
fi
