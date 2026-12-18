#!/usr/bin/env bash
set -euo pipefail

if [[ $# -lt 1 || $# -gt 2 ]]; then
  echo "Usage: $0 <tag> [out_dir]" >&2
  exit 2
fi

tag="$1"
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
out_dir="${2:-${root}/dist}"

if [[ ! "${tag}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+([-.+][0-9A-Za-z.-]+)?$ ]]; then
  echo "Invalid release tag: '${tag}' (expected semver tag like v0.1.0)" >&2
  exit 1
fi

if [[ -z "${out_dir}" || "${out_dir}" == "/" || "${out_dir}" == "." || "${out_dir}" == ".." || "${out_dir}" == "${root}" ]]; then
  echo "Refusing unsafe output directory: '${out_dir}'" >&2
  exit 1
fi

rm -rf "${out_dir}"
mkdir -p "${out_dir}"
out_dir="$(cd "${out_dir}" && pwd)"

stage_parent="$(mktemp -d)"
cleanup() {
  rm -rf "${stage_parent}"
}
trap cleanup EXIT

targets="${TARGETS:-linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64}"

host_os="$(cd "${root}/go" && go env GOHOSTOS)"
host_arch="$(cd "${root}/go" && go env GOHOSTARCH)"

for target in ${targets}; do
  os="${target%/*}"
  arch="${target#*/}"
  if [[ -z "${os}" || -z "${arch}" || "${os}/${arch}" != "${target}" ]]; then
    echo "Invalid target '${target}' (expected os/arch)" >&2
    exit 1
  fi

  stage="${stage_parent}/${os}_${arch}"
  mkdir -p "${stage}"

  bin="eagent"
  if [[ "${os}" == "windows" ]]; then
    bin="eagent.exe"
  fi

  echo "Building ${os}/${arch} (${tag})..."
  (
    cd "${root}/go"
    CGO_ENABLED=0 GOOS="${os}" GOARCH="${arch}" go build \
      -mod=readonly -trimpath -buildvcs=false \
      -ldflags="-s -w -X github.com/AraceaeDai/e-agent/go/internal/cli.Version=${tag}" \
      -o "${stage}/${bin}" ./cmd/eagent
  )

  if [[ "${os}" == "${host_os}" && "${arch}" == "${host_arch}" ]]; then
    got_version="$("${stage}/${bin}" --version)"
    if [[ "${got_version}" != "${tag}" ]]; then
      echo "Version check failed for ${os}/${arch}: got '${got_version}', want '${tag}'" >&2
      exit 1
    fi
  fi

  cp "${root}/LICENSE" "${stage}/LICENSE"
  cp "${root}/README.md" "${stage}/README.md"

  if [[ "${os}" == "windows" ]]; then
    archive="eagent_${tag}_${os}_${arch}.zip"
    if command -v zip >/dev/null 2>&1; then
      (cd "${stage}" && zip -q "${out_dir}/${archive}" "${bin}" LICENSE README.md)
    elif command -v python3 >/dev/null 2>&1; then
      (cd "${stage}" && python3 -m zipfile -c "${out_dir}/${archive}" "${bin}" LICENSE README.md)
    else
      echo "Missing 'zip' or 'python3' to create ${archive}" >&2
      exit 1
    fi
  else
    archive="eagent_${tag}_${os}_${arch}.tar.gz"
    tar -C "${stage}" -czf "${out_dir}/${archive}" "${bin}" LICENSE README.md
  fi
done

(
  cd "${out_dir}"
  shopt -s nullglob
  raw_archives=(eagent_"${tag}"_*.tar.gz eagent_"${tag}"_*.zip)
  if [[ ${#raw_archives[@]} -eq 0 ]]; then
    echo "No release archives generated in ${out_dir}" >&2
    exit 1
  fi
  mapfile -t archives < <(printf '%s\n' "${raw_archives[@]}" | LC_ALL=C sort)
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${archives[@]}" > checksums.txt
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${archives[@]}" > checksums.txt
  else
    echo "Missing 'sha256sum' or 'shasum' to generate checksums.txt" >&2
    exit 1
  fi
)

echo "Release artifacts written to ${out_dir}:"
ls -la "${out_dir}"
