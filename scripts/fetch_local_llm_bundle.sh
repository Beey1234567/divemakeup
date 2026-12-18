#!/usr/bin/env bash
set -euo pipefail

# Fetches SHA-256-verified MIT llama.cpp server binary (b13435) + Apache-2.0 vision GGUF + mmproj
# + upstream licenses into a per-target staging directory suitable for BUNDLE_MODE=bundled packaging.
#
# Usage:
#   OS=darwin  ARCH=arm64 OUT_DIR=dist/local-llm-darwin-arm64  ./scripts/fetch_local_llm_bundle.sh
#   OS=windows ARCH=amd64 OUT_DIR=dist/local-llm-windows-amd64 ./scripts/fetch_local_llm_bundle.sh
#   USE_MIRROR=1 OS=linux ARCH=amd64 OUT_DIR=dist/local-llm-linux-amd64 ./scripts/fetch_local_llm_bundle.sh

OS="${OS:-$(uname -s | tr '[:upper:]' '[:lower:]')}"
ARCH="${ARCH:-$(uname -m)}"
case "$ARCH" in
  arm64|aarch64) ARCH="arm64" ;;
  amd64|x86_64|x64) ARCH="amd64" ;;
  *) echo "FAIL: unsupported ARCH '$ARCH'" >&2; exit 1 ;;
esac

OUT_DIR="${OUT_DIR:-dist/local-llm-${OS}-${ARCH}}"
MODEL_ID="${MODEL_ID:-qwen3-vl-4b-q4}"
USE_MIRROR="${USE_MIRROR:-0}"
LLAMA_TAG="${LLAMA_TAG:-b13435}"

mkdir -p "${OUT_DIR}/bin" "${OUT_DIR}/models" "${OUT_DIR}/licenses"

HF_BASE="https://huggingface.co"
if [[ "$USE_MIRROR" == "1" ]]; then
  HF_BASE="https://hf-mirror.com"
fi

case "$MODEL_ID" in
  qwen3-vl-4b-q4)
    GGUF_FILE="Qwen3VL-4B-Instruct-Q4_K_M.gguf"
    GGUF_URL="${HF_BASE}/Qwen/Qwen3-VL-4B-Instruct-GGUF/resolve/main/${GGUF_FILE}"
    GGUF_SHA256="66358cb18bb6b3b1b6675aa412c7a88ef01d228f481184d13668e5201c730a0a"
    MMPROJ_FILE="mmproj-Qwen3VL-4B-Instruct-Q8_0.gguf"
    MMPROJ_URL="${HF_BASE}/Qwen/Qwen3-VL-4B-Instruct-GGUF/resolve/main/${MMPROJ_FILE}"
    MMPROJ_SHA256="30ba2c7dd3127a4561b6cba9d13d0f711c91bdb38742e2f56d73c8cb596bd06d"
    MODEL_LICENSE_NAME="Apache-2.0 (Qwen3-VL-4B-Instruct)"
    ;;
  gemma4-e4b-q4)
    GGUF_FILE="gemma-4-E4B-it-Q4_0.gguf"
    GGUF_URL="${HF_BASE}/ggml-org/gemma-4-E4B-it-GGUF/resolve/main/${GGUF_FILE}"
    GGUF_SHA256="a555b900214b477d8880e7832e0b8925e139b0159640036b09fe472b6f2097f2"
    MMPROJ_FILE="mmproj-gemma-4-E4B-it-Q8_0.gguf"
    MMPROJ_URL="${HF_BASE}/ggml-org/gemma-4-E4B-it-GGUF/resolve/main/${MMPROJ_FILE}"
    MMPROJ_SHA256="9257f21a0f5358204b4a612cff83fad2e56412f4f607f0049331ce60c0cf9d34"
    MODEL_LICENSE_NAME="Apache-2.0 (Gemma 4 E4B)"
    ;;
  qwen3-vl-8b-q4)
    GGUF_FILE="Qwen3VL-8B-Instruct-Q4_K_M.gguf"
    GGUF_URL="${HF_BASE}/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/${GGUF_FILE}"
    GGUF_SHA256="67d1659bfe71b89d50b45a4ad1a9e5b997e5bb16ce5da66a6a6167abd569e9e2"
    MMPROJ_FILE="mmproj-Qwen3VL-8B-Instruct-Q8_0.gguf"
    MMPROJ_URL="${HF_BASE}/Qwen/Qwen3-VL-8B-Instruct-GGUF/resolve/main/${MMPROJ_FILE}"
    MMPROJ_SHA256="c6ba85508d82f42590e6eb77d5340369ab6fecf107a7561d809523d8aa5f3bfd"
    MODEL_LICENSE_NAME="Apache-2.0 (Qwen3-VL-8B-Instruct)"
    ;;
  *)
    echo "FAIL: unsupported MODEL_ID '$MODEL_ID' (expected qwen3-vl-4b-q4, gemma4-e4b-q4, or qwen3-vl-8b-q4)" >&2
    exit 1
    ;;
esac

# Resolve pinned official ggml-org/llama.cpp b13435 release archive + SHA-256 per OS/ARCH.
PINNED_LLAMA_URL=""
PINNED_LLAMA_SHA256=""
BIN_NAME="llama-server"
case "${OS}/${ARCH}" in
  darwin/arm64)
    PINNED_LLAMA_URL="https://github.com/ggml-org/llama.cpp/releases/download/${LLAMA_TAG}/llama-${LLAMA_TAG}-bin-macos-arm64.tar.gz"
    PINNED_LLAMA_SHA256="b8fc9481304339d3cc5f65765c15a586ac23685a889e7f1c0d72a2e3218240b4"
    ;;
  windows/amd64)
    BIN_NAME="llama-server.exe"
    PINNED_LLAMA_URL="https://github.com/ggml-org/llama.cpp/releases/download/${LLAMA_TAG}/llama-${LLAMA_TAG}-bin-win-vulkan-x64.zip"
    PINNED_LLAMA_SHA256="3944d9c22ea564b768eff65086dd701686912b9d4c4f88306dff6fe9c35fffc4"
    ;;
  windows/arm64)
    BIN_NAME="llama-server.exe"
    PINNED_LLAMA_URL="https://github.com/ggml-org/llama.cpp/releases/download/${LLAMA_TAG}/llama-${LLAMA_TAG}-bin-win-vulkan-arm64.zip"
    PINNED_LLAMA_SHA256="b8fa762e2f71820b6a65097eb5a9cdef511e2dc034b1e46863fc2bdb7da24d2d"
    ;;
  linux/amd64)
    PINNED_LLAMA_URL="https://github.com/ggml-org/llama.cpp/releases/download/${LLAMA_TAG}/llama-${LLAMA_TAG}-bin-ubuntu-vulkan-x64.tar.gz"
    PINNED_LLAMA_SHA256="ee501b9984abf969c13f98bf05b71046f8d15020fcf7049af11bc17769afc2e4"
    ;;
  linux/arm64)
    PINNED_LLAMA_URL="https://github.com/ggml-org/llama.cpp/releases/download/${LLAMA_TAG}/llama-${LLAMA_TAG}-bin-ubuntu-vulkan-arm64.tar.gz"
    PINNED_LLAMA_SHA256="3b9613b5b50d0c5ee24569d3d41596fb12e646ced50109d9040982dc6a529394"
    ;;
  *)
    if [[ -z "${LLAMA_SERVER_URL:-}" || -z "${LLAMA_SERVER_SHA256:-}" ]]; then
      echo "FAIL: no official prebuilt llama.cpp ${LLAMA_TAG} archive exists for ${OS}/${ARCH} (set both LLAMA_SERVER_URL and LLAMA_SERVER_SHA256 to supply a verified archive)" >&2
      exit 1
    fi
    ;;
esac

LLAMA_URL="${LLAMA_SERVER_URL:-$PINNED_LLAMA_URL}"
LLAMA_SHA256="${LLAMA_SERVER_SHA256:-$PINNED_LLAMA_SHA256}"

sha256_of() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" | awk '{print tolower($1)}'
  else
    LC_ALL=C shasum -a 256 "$f" | awk '{print tolower($1)}'
  fi
}

verify_sha256() {
  local file="$1"
  local want
  want="$(printf '%s' "$2" | tr '[:upper:]' '[:lower:]')"
  if [[ ${#want} -ne 64 ]]; then
    echo "FAIL: missing valid 64-hex SHA-256 digest for ${file}" >&2
    exit 1
  fi
  local got
  got="$(sha256_of "$file")"
  if [[ "$got" != "$want" ]]; then
    echo "FAIL: SHA-256 mismatch for ${file}: expected ${want}, got ${got}" >&2
    rm -f "$file"
    exit 1
  fi
}

download_verified() {
  local url="$1"
  local dest="$2"
  local want_sha="$3"
  if [[ "$url" != https://* ]]; then
    echo "FAIL: download URL must use https:// (${url})" >&2
    exit 1
  fi
  if [[ -s "$dest" ]]; then
    verify_sha256 "$dest" "$want_sha"
    echo "  -> verified cached: ${dest}"
    return 0
  fi
  echo "  -> fetching ${url}"
  curl -fL --proto '=https' --retry 3 --retry-delay 2 -o "${dest}.part" "$url"
  verify_sha256 "${dest}.part" "$want_sha"
  mv "${dest}.part" "$dest"
}

echo "=== Staging verified Bundled Local LLM (${OS}/${ARCH}, model=${MODEL_ID}, llama.cpp=${LLAMA_TAG}) into ${OUT_DIR} ==="
download_verified "$GGUF_URL" "${OUT_DIR}/models/${GGUF_FILE}" "$GGUF_SHA256"
download_verified "$MMPROJ_URL" "${OUT_DIR}/models/${MMPROJ_FILE}" "$MMPROJ_SHA256"

if [[ ! -s "${OUT_DIR}/bin/${BIN_NAME}" ]]; then
  TMP_ARC="$(mktemp -d)"
  trap 'rm -rf -- "$TMP_ARC"' EXIT
  ARC_PATH="${TMP_ARC}/llama.pkg"
  download_verified "$LLAMA_URL" "$ARC_PATH" "$LLAMA_SHA256"
  mkdir -p "${TMP_ARC}/ext"

  # Inspect archive entries for path traversal before extraction (fail-closed).
  if [[ "$LLAMA_URL" == *.zip ]]; then
    python3 - "$ARC_PATH" "${TMP_ARC}/ext" <<'PY'
import os, sys, zipfile
arc, dst = sys.argv[1], os.path.abspath(sys.argv[2])
with zipfile.ZipFile(arc) as zf:
    for info in zf.infolist():
        name = info.filename.replace("\\", "/")
        if name.startswith("/") or ".." in name.split("/"):
            raise SystemExit(f"FAIL: unsafe zip entry {info.filename!r}")
    zf.extractall(dst)
PY
  else
    if tar -tzf "$ARC_PATH" | grep -Eq '(^/|(^|/)\.\.(/|$))'; then
      echo "FAIL: unsafe tar entry detected in ${LLAMA_URL}" >&2
      exit 1
    fi
    tar -xzf "$ARC_PATH" -C "${TMP_ARC}/ext"
  fi

  FOUND_BIN="$(find "${TMP_ARC}/ext" -type f -name "$BIN_NAME" | head -n1)"
  if [[ -z "$FOUND_BIN" ]]; then
    echo "FAIL: ${BIN_NAME} not found inside verified archive ${LLAMA_URL}" >&2
    exit 1
  fi
  cp -R "$(dirname "$FOUND_BIN")/." "${OUT_DIR}/bin/"
  chmod 0755 "${OUT_DIR}/bin/${BIN_NAME}" || true
fi

if [[ ! -s "${OUT_DIR}/bin/${BIN_NAME}" ]]; then
  echo "FAIL: ${OUT_DIR}/bin/${BIN_NAME} is missing after staging" >&2
  exit 1
fi

# Stage required upstream license notices alongside bundled runtime & model artifacts.
cat > "${OUT_DIR}/licenses/THIRD_PARTY_LOCAL_LLM_NOTICES.txt" <<EOF
Dive Makeup Bundled Local Inference Runtime & Model Notices
===========================================================

1. llama.cpp (${LLAMA_TAG}) — MIT License
   Source: https://github.com/ggml-org/llama.cpp
   Asset:  ${LLAMA_URL}
   SHA256: ${LLAMA_SHA256}
   Copyright (c) 2023-2026 The ggml authors. Licensed under the MIT License.

2. Preloaded Vision Model (${MODEL_ID}) — ${MODEL_LICENSE_NAME}
   GGUF:   ${GGUF_FILE} (SHA256: ${GGUF_SHA256})
   MMProj: ${MMPROJ_FILE} (SHA256: ${MMPROJ_SHA256})
   Licensed under the Apache License, Version 2.0 (http://www.apache.org/licenses/LICENSE-2.0).
EOF
if [[ -f "${OUT_DIR}/bin/LICENSE" ]]; then
  cp "${OUT_DIR}/bin/LICENSE" "${OUT_DIR}/licenses/LICENSE-llama.cpp-MIT.txt"
fi

echo "=== Verified staging complete: ${OUT_DIR} ==="
ls -lh "${OUT_DIR}/bin/${BIN_NAME}" "${OUT_DIR}/models" "${OUT_DIR}/licenses"
