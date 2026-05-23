#!/usr/bin/env bash

set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "${ROOT_DIR}"

GO="${GO:-go}"
DIST_DIR="${DIST_DIR:-dist}"
BINARY="codag"
PLATFORMS=(
  "darwin/amd64"
  "darwin/arm64"
  "linux/amd64"
  "linux/arm64"
  "windows/amd64"
  "windows/arm64"
)

version_from_git() {
  local tag
  tag="$(git describe --tags --abbrev=0 2>/dev/null || true)"
  tag="${tag#v}"
  if [[ -n "${tag}" ]]; then
    printf '%s\n' "${tag}"
    return
  fi
  printf 'dev\n'
}

commit_from_git() {
  git rev-parse --short HEAD 2>/dev/null || printf 'none\n'
}

checksum_file() {
  local file="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "${file}"
    return
  fi
  shasum -a 256 "${file}"
}

VERSION="${VERSION:-$(version_from_git)}"
COMMIT="${COMMIT:-$(commit_from_git)}"
BUILD_DATE="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
LDFLAGS="-s -w -X github.com/codag-megalith/codag-cli/cmd.Version=${VERSION} -X github.com/codag-megalith/codag-cli/cmd.Commit=${COMMIT} -X github.com/codag-megalith/codag-cli/cmd.BuildDate=${BUILD_DATE}"

if [[ -z "${DIST_DIR}" || "${DIST_DIR}" == "/" ]]; then
  printf 'refusing unsafe DIST_DIR=%q\n' "${DIST_DIR}" >&2
  exit 1
fi

rm -rf "${DIST_DIR}"
mkdir -p "${DIST_DIR}"

for platform in "${PLATFORMS[@]}"; do
  os="${platform%/*}"
  arch="${platform#*/}"
  name="codag_${os}_${arch}"
  out_dir="${DIST_DIR}/${name}"
  binary_path="${out_dir}/${BINARY}"
  archive_path="${DIST_DIR}/${name}.tar.gz"

  if [[ "${os}" == "windows" ]]; then
    binary_path="${binary_path}.exe"
    archive_path="${DIST_DIR}/${name}.zip"
  fi

  mkdir -p "${out_dir}"
  printf 'building %s/%s\n' "${os}" "${arch}"
  CGO_ENABLED=0 GOOS="${os}" GOARCH="${arch}" "${GO}" build -trimpath -ldflags "${LDFLAGS}" -o "${binary_path}" .

  if [[ "${os}" == "windows" ]]; then
    (cd "${out_dir}" && zip -q "../${name}.zip" "${BINARY}.exe")
  else
    tar -C "${out_dir}" -czf "${archive_path}" "${BINARY}"
  fi
done

(
  cd "${DIST_DIR}"
  : > checksums.txt
  for artifact in codag_*.tar.gz codag_*.zip; do
    [[ -e "${artifact}" ]] || continue
    checksum_file "${artifact}" >> checksums.txt
  done
)

printf 'built artifacts in %s\n' "${DIST_DIR}"
