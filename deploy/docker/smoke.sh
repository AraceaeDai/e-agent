#!/bin/bash
set -euo pipefail
test "$PWD" = /workspace
if [[ $1 == setup ]]; then
  printf 'offline-test-key\n/new\n/exit\n' | EAGENT_PLAIN=1 timeout 10 script -qec "eagent setup" /dev/null >/dev/null
  test "$(stat -c %a /root/.config/eagent/deepseek/key)" = 600
  touch /workspace/marker
  exit 0
fi
test "$1" = check
test -f /workspace/marker
id=$(find /root/.config/eagent -name '*.json' -printf '%f' | sed 's/\.json$//')
test -n "$id"
printf '/resume %s\n/exit\n' "$id" | eagent | grep -F "resumed $id"
# The network is disabled. Only the official endpoint should reach transport.
printf 'probe\n/exit\n' | eagent | grep -F 'model connection failed'
printf 'probe\n/exit\n' | OPENAI_BASE_URL=https://api.deepseek.com.invalid eagent 2>&1 | grep -F 'set OPENAI_MODEL and OPENAI_API_KEY'
