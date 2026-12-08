#!/bin/sh
# One image, one local URL. First successful setup starts the engine.
set -eu
state=/work/state
config="$state/engine.json"
plan=/run/terabeckup/setup-plan.json
if [ ! -e "$config" ] && [ ! -L "$config" ]; then
    terabeckup -state-dir "$state" -listen 0.0.0.0:8080 -allow-non-loopback -local-account -setup-plan "$plan" setup &
    child=$!
    trap 'kill -TERM "$child" 2>/dev/null || true; wait "$child" || true; exit 0' TERM INT
    wait "$child"
    trap - TERM INT
    [ -f "$config" ] || exit 0
fi
# Existing manual-token installs retain their original login.
if [ -f "$state/local-account.json" ]; then
    set -- -local-account
else
    set --
fi
exec terabeckup -state-dir "$state" -listen 0.0.0.0:8080 -allow-non-loopback "$@" -config "$config" serve
