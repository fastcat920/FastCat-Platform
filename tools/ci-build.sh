#!/bin/bash
# No credentials, signing or publication in this workflow.
set -euo pipefail
cd "$(dirname "$0")/.."
source tools/native-version.sh
mkdir -p build
export FCP_CANDIDATES="${FCP_CANDIDATES:-$PWD/build/candidates}"
if [[ -n "${FCP_PUBLIC_BOOTSTRAP_JSON:-}" ]];then
 printf '%s\n' "$FCP_PUBLIC_BOOTSTRAP_JSON" >build/candidate-input.json
else
 cp deploy/oss/ci-bootstrap.json build/candidate-input.json
fi
go run ./cmd/fcp-config bootstrap build/candidate-input.json >build/candidate-public.json
export FCP_OSS_BOOTSTRAP="$PWD/build/candidate-public.json"
case "${1:-}" in
 verify) python3 tools/test-candidates.py; python3 tools/candidates.py verify;;
 android|desktop|apple|all)
  export FCP_MATRIX_PART="$1" FCP_SPLIT_APKS=1
  shift
  bash tools/test-native-matrix.sh "$@"
  if [[ "$FCP_MATRIX_PART" == all ]];then python3 tools/candidates.py verify;fi
  ;;
 *) echo 'ci-build.sh android|desktop|apple|all|verify' >&2; exit 2;;
esac
