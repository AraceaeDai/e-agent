#!/bin/bash
set -eu

dir="${XDG_CONFIG_HOME:-$HOME/.config}/eagent/deepseek"
case "${OPENAI_BASE_URL:-}" in
  https://api.deepseek.com|https://api.deepseek.com/|https://api.deepseek.com/v1|https://api.deepseek.com/v1/) official=yes ;;
  *) official=no ;;
esac

save_key() (
  umask 077
  mkdir -p "$dir"
  chmod 700 "$dir"
  read -r -s -p 'DeepSeek API Key (hidden): ' key
  printf '\n'
  [[ $key =~ ^[a-zA-Z0-9._-]+$ ]] || { echo 'Invalid key format' >&2; exit 1; }
  tmp=$(mktemp "$dir/key.XXXXXX")
  trap 'rm -f "$tmp"' EXIT
  printf '%s' "$key" > "$tmp"
  mv -f "$tmp" "$dir/key"
)

if [[ ${1:-} == setup ]]; then
  [[ $official == yes && -t 0 ]] || { echo 'Setup requires a terminal and the official DeepSeek endpoint.' >&2; exit 1; }
  save_key
  unset OPENAI_API_KEY
  shift
fi
if [[ $official == yes && -z ${OPENAI_API_KEY:-} && -s "$dir/key" ]]; then
  OPENAI_API_KEY=$(cat "$dir/key")
  export OPENAI_API_KEY
fi
if [[ -z ${OPENAI_API_KEY:-} ]]; then
  echo 'No API key. Use setup for DeepSeek or pass OPENAI_API_KEY at runtime.' >&2
fi
exec /usr/local/lib/eagent "$@"
