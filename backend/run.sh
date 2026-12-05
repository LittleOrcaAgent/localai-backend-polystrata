#!/bin/sh
# LocalAI starts this backend as: run.sh --addr <host>:<port>
# The PolyStrata tree it drives sits in app/ beside this script.
set -eu
HERE=$(dirname "$(realpath "$0")")
exec "$HERE/polystrata-backend" "$@"
