#!/usr/bin/env bash
set -euo pipefail

export DOCKER_BUILDKIT=1

go_image="${1:-${GO_IMAGE:-golang:1.25.4}}"
slim_image="${2:-${SLIM_IMAGE:-debian:bookworm-slim}}"

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
dockerfile="${root}/deploy/docker/Dockerfile"
smoke="${root}/deploy/docker/smoke.sh"

build_args=(
  --progress=plain
  --build-arg "GO_IMAGE=${go_image}"
  --build-arg "SLIM_IMAGE=${slim_image}"
  -f "${dockerfile}"
)

volumes=()
images=()

cleanup() {
  if [[ ${#volumes[@]} -gt 0 ]]; then
    docker volume rm -f "${volumes[@]}" >/dev/null 2>&1 || true
  fi
  if [[ ${#images[@]} -gt 0 ]]; then
    docker image rm -f "${images[@]}" >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

driver="$(docker buildx inspect 2>/dev/null | awk '/^Driver:/ {print $2; exit}' || true)"
test_output_args=()
if [[ "${driver}" == "docker-container" ]]; then
  test_output_args=(--output type=cacheonly)
fi

docker buildx build "${build_args[@]}" --target test --no-cache-filter test ${test_output_args[@]+"${test_output_args[@]}"} "${root}"

run_id="$(date +%s)-$$"
for target in runtime runtime-slim; do
  # Use disposable volumes and a fake credential. Never read the developer's config.
  id="eagent-check-${target}-${run_id}"
  tag="e-agent:${id}"
  work_vol="${id}-work"
  config_vol="${id}-config"

  images+=("${tag}")
  volumes+=("${work_vol}" "${config_vol}")

  docker buildx build "${build_args[@]}" --target "${target}" --load -t "${tag}" "${root}"

  uid="$(docker run --rm --network none --entrypoint id "${tag}" -u)"
  if [[ -z "${uid}" || "${uid}" == "0" ]]; then
    echo "FAIL: ${target} must run as a non-root user (got uid '${uid}')" >&2
    exit 1
  fi

  if [[ "${target}" == "runtime" ]]; then
    docker run --rm --network none --entrypoint go "${tag}" version >/dev/null
  else
    if docker run --rm --network none --entrypoint bash "${tag}" -c 'command -v go >/dev/null 2>&1'; then
      echo "FAIL: runtime-slim must not include the Go toolchain" >&2
      exit 1
    fi
  fi

  run_args=(
    --rm
    --network none
    -v "${work_vol}:/workspace"
    -v "${config_vol}:/home/eagent/.config/eagent"
    -v "${smoke}:/smoke.sh:ro"
    --entrypoint bash
    "${tag}"
    /smoke.sh
  )
  docker run "${run_args[@]}" setup
  docker run "${run_args[@]}" check
done

echo 'PASS: Docker test, runtime, runtime-slim, non-root, session recovery and credential isolation'
