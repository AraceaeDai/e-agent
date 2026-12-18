#!/bin/sh
set -eu

TMP_DIR=""
DEST_TMP=""

cleanup() {
  if [ -n "${DEST_TMP:-}" ] && [ -f "${DEST_TMP}" ]; then
    rm -f "${DEST_TMP}"
  fi
  if [ -n "${TMP_DIR:-}" ] && [ -d "${TMP_DIR}" ]; then
    rm -rf "${TMP_DIR}"
  fi
}

die() {
  printf 'Error: %s\n' "$*" >&2
  exit 1
}

usage() {
  cat <<'EOF'
Install eagent from GitHub Releases.

Usage:
  install.sh [options]

Options:
  -v, --version <tag>  Install a specific release tag (default: latest)
  -d, --dir <path>     Install directory (default: ~/.local/bin)
      --uninstall      Remove installed eagent binary
  -h, --help           Show this help message

Environment variables:
  EAGENT_VERSION          Release tag or "latest"
  EAGENT_INSTALL_DIR      Target installation directory
  EAGENT_REPO             GitHub repository (default: AraceaeDai/e-agent)
  EAGENT_RELEASE_BASE_URL Custom releases base URL
EOF
}

detect_os() {
  os_raw="$(uname -s)"
  case "${os_raw}" in
    Linux)
      printf 'linux\n'
      ;;
    Darwin)
      printf 'darwin\n'
      ;;
    MINGW*|MSYS*|CYGWIN*)
      die "Windows shell detected (${os_raw}). Run PowerShell instead: powershell -c \"irm https://raw.githubusercontent.com/${REPO}/main/scripts/install.ps1 | iex\""
      ;;
    *)
      die "Unsupported operating system: ${os_raw}"
      ;;
  esac
}

detect_arch() {
  target_os="$1"
  arch_raw="$(uname -m)"
  case "${arch_raw}" in
    x86_64|amd64)
      if [ "${target_os}" = "darwin" ]; then
        if [ "$(sysctl -n sysctl.proc_translated 2>/dev/null || printf '0')" = "1" ]; then
          printf 'arm64\n'
          return 0
        fi
      fi
      printf 'amd64\n'
      ;;
    arm64|aarch64)
      printf 'arm64\n'
      ;;
    *)
      die "Unsupported CPU architecture: ${arch_raw}"
      ;;
  esac
}

download_file() {
  src_url="$1"
  dst_path="$2"
  if command -v curl >/dev/null 2>&1; then
    curl -fsSL -o "${dst_path}" "${src_url}"
  elif command -v wget >/dev/null 2>&1; then
    wget -qO "${dst_path}" "${src_url}"
  else
    die "Neither curl nor wget is installed."
  fi
}

resolve_latest_tag() {
  latest_url="${RELEASE_BASE_URL}/latest"
  effective_url=""

  if command -v curl >/dev/null 2>&1; then
    if ! effective_url="$(curl -fsSLI -o /dev/null -w '%{url_effective}' "${latest_url}" 2>/dev/null)"; then
      effective_url="$(curl -fsSL -o /dev/null -w '%{url_effective}' "${latest_url}" 2>/dev/null || true)"
    fi
  elif command -v wget >/dev/null 2>&1; then
    wget_out="$(wget --max-redirect=10 --spider -S "${latest_url}" 2>&1 || true)"
    effective_url="$(printf '%s\n' "${wget_out}" | tr -d '\r' | sed -n 's/^[[:space:]]*[Ll]ocation:[[:space:]]*\([^[:space:]]*\).*$/\1/p' | tail -n 1)"
    if [ -z "${effective_url}" ]; then
      wget_out="$(wget --max-redirect=10 -S -O /dev/null "${latest_url}" 2>&1 || true)"
      effective_url="$(printf '%s\n' "${wget_out}" | tr -d '\r' | sed -n 's/^[[:space:]]*[Ll]ocation:[[:space:]]*\([^[:space:]]*\).*$/\1/p' | tail -n 1)"
    fi
  else
    die "Neither curl nor wget is installed."
  fi

  case "${effective_url}" in
    *"/tag/"*)
      resolved_tag="${effective_url##*/tag/}"
      resolved_tag="${resolved_tag%%[?#]*}"
      resolved_tag="${resolved_tag%/}"
      ;;
    *)
      resolved_tag=""
      ;;
  esac

  if [ -z "${resolved_tag}" ]; then
    die "No published release found for ${REPO}. Check ${RELEASE_BASE_URL} or install from source with: go install github.com/AraceaeDai/e-agent/go/cmd/eagent@latest"
  fi
  printf '%s\n' "${resolved_tag}"
}

validate_tag() {
  raw_tag="$1"
  case "${raw_tag}" in
    v*) norm_tag="${raw_tag}" ;;
    *) norm_tag="v${raw_tag}" ;;
  esac

  case "${norm_tag}" in
    */*|*..*)
      die "Invalid version tag: ${raw_tag}"
      ;;
  esac

  if ! printf '%s\n' "${norm_tag}" | grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+([-.+][0-9A-Za-z.-]+)?$'; then
    die "Invalid version tag '${raw_tag}' (expected semver tag like v0.1.0)."
  fi
  printf '%s\n' "${norm_tag}"
}

compute_sha256() {
  file_path="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${file_path}" | awk '{ print $1 }'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "${file_path}" | awk '{ print $1 }'
  elif command -v openssl >/dev/null 2>&1; then
    openssl dgst -sha256 "${file_path}" | awk '{ print $NF }'
  else
    die "SHA256 verification requires sha256sum, shasum, or openssl."
  fi
}

main() {
  REPO="${EAGENT_REPO:-AraceaeDai/e-agent}"
  INSTALL_DIR="${EAGENT_INSTALL_DIR:-${HOME}/.local/bin}"
  VERSION="${EAGENT_VERSION:-latest}"
  RELEASE_BASE_URL="${EAGENT_RELEASE_BASE_URL:-https://github.com/${REPO}/releases}"
  RELEASE_BASE_URL="${RELEASE_BASE_URL%/}"
  UNINSTALL="0"

  while [ $# -gt 0 ]; do
    case "$1" in
      -v|--version)
        if [ $# -lt 2 ]; then
          die "Missing value for $1"
        fi
        VERSION="$2"
        shift 2
        ;;
      --version=*)
        VERSION="${1#*=}"
        shift
        ;;
      -d|--dir)
        if [ $# -lt 2 ]; then
          die "Missing value for $1"
        fi
        INSTALL_DIR="$2"
        shift 2
        ;;
      --dir=*)
        INSTALL_DIR="${1#*=}"
        shift
        ;;
      --uninstall)
        UNINSTALL="1"
        shift
        ;;
      -h|--help)
        usage
        return 0
        ;;
      *)
        die "Unknown option: $1 (run with --help for usage)"
        ;;
    esac
  done

  if [ -z "${INSTALL_DIR}" ]; then
    die "Install directory cannot be empty."
  fi

  if [ "${UNINSTALL}" = "1" ]; then
    target_bin="${INSTALL_DIR}/eagent"
    if [ -f "${target_bin}" ]; then
      rm -f "${target_bin}"
      printf 'Removed %s\n' "${target_bin}"
    else
      printf 'eagent is not installed at %s\n' "${target_bin}"
    fi
    printf 'Sessions and config under ~/.config/eagent were preserved.\n'
    return 0
  fi

  if ! command -v tar >/dev/null 2>&1; then
    die "tar is required to extract release archives."
  fi

  target_os="$(detect_os)"
  target_arch="$(detect_arch "${target_os}")"

  if [ "${VERSION}" = "latest" ] || [ -z "${VERSION}" ]; then
    raw_version="$(resolve_latest_tag)"
  else
    raw_version="${VERSION}"
  fi
  tag="$(validate_tag "${raw_version}")"

  trap cleanup EXIT INT TERM
  TMP_DIR="$(mktemp -d 2>/dev/null || mktemp -d -t eagent)"

  archive="eagent_${tag}_${target_os}_${target_arch}.tar.gz"
  archive_url="${RELEASE_BASE_URL}/download/${tag}/${archive}"
  checksums_url="${RELEASE_BASE_URL}/download/${tag}/checksums.txt"

  printf 'Downloading eagent %s (%s/%s)...\n' "${tag}" "${target_os}" "${target_arch}"
  if ! download_file "${archive_url}" "${TMP_DIR}/${archive}"; then
    die "Failed to download ${archive_url}"
  fi
  if ! download_file "${checksums_url}" "${TMP_DIR}/checksums.txt"; then
    die "Failed to download ${checksums_url}"
  fi

  expected_sha="$(awk -v f="${archive}" '{ gsub(/\r$/, "", $2); if ($2 == f || $2 == "*" f) { print $1; exit } }' "${TMP_DIR}/checksums.txt" | tr '[:upper:]' '[:lower:]')"
  if [ -z "${expected_sha}" ]; then
    die "Checksum entry for ${archive} not found in checksums.txt."
  fi

  actual_sha="$(compute_sha256 "${TMP_DIR}/${archive}" | tr '[:upper:]' '[:lower:]')"
  if [ "${actual_sha}" != "${expected_sha}" ]; then
    die "Checksum mismatch for ${archive}: expected ${expected_sha}, got ${actual_sha}"
  fi

  mkdir -p "${TMP_DIR}/extract"
  tar -xzf "${TMP_DIR}/${archive}" -C "${TMP_DIR}/extract"

  if [ ! -f "${TMP_DIR}/extract/eagent" ]; then
    die "eagent binary not found in ${archive}"
  fi

  mkdir -p "${INSTALL_DIR}"
  DEST_TMP="${INSTALL_DIR}/.eagent.tmp.$$"
  cp "${TMP_DIR}/extract/eagent" "${DEST_TMP}"
  chmod 0755 "${DEST_TMP}"
  mv -f "${DEST_TMP}" "${INSTALL_DIR}/eagent"
  DEST_TMP=""

  installed_ver="$("${INSTALL_DIR}/eagent" --version 2>/dev/null || printf '%s' "${tag}")"
  printf 'Installed eagent %s to %s/eagent\n' "${installed_ver}" "${INSTALL_DIR}"

  case ":${PATH:-}:" in
    *":${INSTALL_DIR}:"*)
      ;;
    *)
      printf '\n%s is not in PATH. Add it to your shell profile:\n' "${INSTALL_DIR}"
      printf '  export PATH="%s:$PATH"\n' "${INSTALL_DIR}"
      ;;
  esac
}

main "$@"
