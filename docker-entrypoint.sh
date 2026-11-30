#!/usr/bin/env sh
set -eu

umask 077
if [ "${1:-}" = "actovo" ] && [ "${2:-}" = "serve" ]; then
  actovo skill bootstrap --bundle /usr/local/share/actovo/core-skills
fi
exec "$@"
