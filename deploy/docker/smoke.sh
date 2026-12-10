#!/bin/bash
set -euo pipefail
test "$(id -u)" -ne 0
test "$PWD" = /workspace
config_dir="${XDG_CONFIG_HOME:-$HOME/.config}/eagent"
if [[ $1 == setup ]]; then
  printf 'offline-test-key\n/new\n/exit\n' | EAGENT_PLAIN=1 timeout 10 script -qec "eagent setup" /dev/null >/dev/null
  test "$(stat -c %a "$config_dir/deepseek/key")" = 600
  touch /workspace/marker
  exit 0
fi
test "$1" = check
test -f /workspace/marker
id=$(find "$config_dir" -name '*.json' -printf '%f' | sed 's/\.json$//')
test -n "$id"
printf '/resume %s\n/exit\n' "$id" | eagent | grep -F "resumed $id"
# The network is disabled. Only the official endpoint should reach transport.
printf 'probe\n/exit\n' | eagent | grep -F 'model connection failed'
printf 'probe\n/exit\n' | OPENAI_BASE_URL=https://api.deepseek.com.invalid eagent 2>&1 | grep -F 'set OPENAI_MODEL and OPENAI_API_KEY'
