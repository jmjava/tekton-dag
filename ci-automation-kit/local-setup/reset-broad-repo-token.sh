#!/usr/bin/env bash
# Create/rotate GitHub PAT storage locally and validate it.
# Does NOT upload to Cursor — prints dashboard instructions when done.
set -euo pipefail

CONFIG_DIR="${JMJAVA_CONFIG_DIR:-$HOME/.config/jmjava}"
TOKEN_FILE="${BROAD_TOKEN_FILE:-$CONFIG_DIR/broad_repo_token}"
CURSOR_ENV_URL="${CURSOR_ENV_URL:-https://cursor.com/dashboard/cloud-agents/environments}"

mkdir -p "$CONFIG_DIR"
chmod 700 "$CONFIG_DIR"

echo "GitHub PAT reset (stored locally at $TOKEN_FILE)"
echo "Create a token at: https://github.com/settings/tokens"
echo "  Classic scopes: repo, workflow, read:org (read:org required for gh auth login --with-token)"
echo "  Fine-grained: Contents + Actions read/write on target repos"
echo ""
read -r -s -p "Paste new PAT (hidden): " NEW_TOKEN
echo ""

if [[ -z "$NEW_TOKEN" ]]; then
  echo "Empty token; aborting." >&2
  exit 1
fi

# Validate
USER_JSON="$(curl -fsSL -H "Authorization: Bearer ${NEW_TOKEN}" https://api.github.com/user)"
LOGIN="$(echo "$USER_JSON" | jq -r .login)"
if [[ -z "$LOGIN" || "$LOGIN" == "null" ]]; then
  echo "Token invalid (could not read /user)." >&2
  exit 1
fi

echo "OK: authenticated as $LOGIN"

for repo in jmjava/tekton-dag jmjava/slm-test-gen menkelabs/camera_recorder; do
  PUSH="$(curl -fsSL -H "Authorization: Bearer ${NEW_TOKEN}" "https://api.github.com/repos/${repo}" | jq -r .permissions.push)"
  echo "  $repo push=$PUSH"
done

umask 177
printf '%s' "$NEW_TOKEN" >"$TOKEN_FILE"
echo "Wrote $TOKEN_FILE (mode 600)"

# Local gh (optional)
if command -v gh >/dev/null 2>&1; then
  echo "$NEW_TOKEN" | gh auth login --hostname github.com --with-token 2>/dev/null || true
  gh auth setup-git 2>/dev/null || true
  echo "Configured local gh auth for $LOGIN"
fi

if command -v pbcopy >/dev/null 2>&1; then
  printf '%s' "$NEW_TOKEN" | pbcopy
  echo "Token copied to clipboard (paste into Cursor Secrets once, then clear clipboard if you like)."
fi

if command -v open >/dev/null 2>&1; then
  read -r -p "Open Cursor environments in browser? [y/N] " OPEN
  if [[ "${OPEN,,}" == "y" ]]; then
    open "$CURSOR_ENV_URL"
  fi
fi

cat <<EOF

--- Cursor Cloud (manual one-time per environment) ---
1. Open: $CURSOR_ENV_URL
2. Pick your default environment (e.g. jmjava-broad)
3. Secrets → set:
     BROAD_REPO_TOKEN = (same PAT)
     GH_TOKEN         = (optional, same)
     GITHUB_TOKEN     = (optional, same)
4. Save → trigger a new environment build or start a fresh agent

--- Use on this machine ---
  export GH_TOKEN="\$(cat $TOKEN_FILE)"
  export BROAD_REPO_TOKEN="\$GH_TOKEN"

Do not commit $TOKEN_FILE or paste the token in agent chat.
EOF