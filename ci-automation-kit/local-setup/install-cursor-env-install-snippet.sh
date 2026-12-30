#!/usr/bin/env bash
# Print install/start snippets for Cursor environment.json (no secrets in output).
set -euo pipefail
cat <<'SNIPPET'
Add to your Cloud Environment "install" (or end of baseInstall):

  # BROAD_REPO_TOKEN is injected by Cursor Secrets; git/gh ignore it unless GH_TOKEN is set.
  export GH_TOKEN="${BROAD_REPO_TOKEN}"
  export GITHUB_TOKEN="${BROAD_REPO_TOKEN}"
  if [ -n "${BROAD_REPO_TOKEN:-}" ]; then
  echo "${BROAD_REPO_TOKEN}" | gh auth login --hostname github.com --with-token || true
  gh auth setup-git || true
  fi

Put the same exports in "start" so every agent boot picks up the PAT without relying on stale snapshot auth.

Secrets required in the same environment (dashboard only):
  - BROAD_REPO_TOKEN (required)
  - GH_TOKEN / GITHUB_TOKEN (optional mirrors)

Primary repo: pick your daily driver (e.g. jmjava/tekton-dag).
Attach extra repos in the environment UI as needed.
SNIPPET