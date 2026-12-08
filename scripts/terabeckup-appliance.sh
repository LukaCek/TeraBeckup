#!/bin/sh
# A single image runs offline setup on a fresh install and the same engine
# after an explicit container restart. The generated config is not re-created.
set -eu
state=/work/state
config="$state/engine.json"
plan=/run/terabeckup/setup-plan.json
if [ -e "$config" ] || [ -L "$config" ]; then
    exec terabeckup -state-dir "$state" -listen 0.0.0.0:8080 -allow-non-loopback -config "$config" serve
fi
exec terabeckup -state-dir "$state" -listen 0.0.0.0:8080 -allow-non-loopback -setup-plan "$plan" setup
