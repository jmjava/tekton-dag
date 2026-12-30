#!/usr/bin/env bash
set -euo pipefail
CONFIG_DIR="${JMJAVA_CONFIG_DIR:-$HOME/.config/jmjava}"
TOKEN_FILE="${BROAD_TOKEN_FILE:-$CONFIG_DIR/broad_repo_token}"

if [[ -n "${GH_TOKEN:-}" ]]; then
  TOKEN="$GH_TOKEN"
elif [[ -f "$TOKEN_FILE" ]]; then
  TOKEN="$(cat "$TOKEN_FILE")"
else
  echo "Set GH_TOKEN or run reset-broad-repo-token.sh first." >&2
  exit 1
fi

AUTH=(-H "Authorization: Bearer ${TOKEN}")

echo "User: $(curl -fsSL "${AUTH[@]}" https://api.github.com/user | jq -r .login)"

REPOS=(
  jmjava/tekton-dag
  jmjava/upvoted
  jmjava/slm-test-gen
  jmjava/orch-guide
  menkelabs/camera_recorder
  menkelabs/datadog-drilldown
)

for r in "${REPOS[@]}"; do
  PERMS="$(curl -fsSL "${AUTH[@]}" "https://api.github.com/repos/${r}" | jq -c .permissions 2>/dev/null || echo null)"
  echo "$r $PERMS"
done