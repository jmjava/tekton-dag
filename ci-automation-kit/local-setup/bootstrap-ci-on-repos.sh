#!/usr/bin/env bash
# From your machine: clone/update repos and add standard ci.yml via PR branch.
# Usage: ./bootstrap-ci-on-repos.sh jmjava/slm-test-gen [more repos...]
set -euo pipefail

CONFIG_DIR="${JMJAVA_CONFIG_DIR:-$HOME/.config/jmjava}"
TOKEN_FILE="${BROAD_TOKEN_FILE:-$CONFIG_DIR/broad_repo_token}"
KIT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
WORKDIR="${WORKDIR:-$HOME/src/jmjava-bootstrap}"

if [[ -n "${GH_TOKEN:-}" ]]; then
  :
elif [[ -f "$TOKEN_FILE" ]]; then
  export GH_TOKEN="$(cat "$TOKEN_FILE")"
else
  echo "GH_TOKEN or $TOKEN_FILE required." >&2
  exit 1
fi

export GITHUB_TOKEN="$GH_TOKEN"
echo "$GH_TOKEN" | gh auth login --hostname github.com --with-token >/dev/null 2>&1 || true
gh auth setup-git >/dev/null 2>&1 || true

mkdir -p "$WORKDIR"
BRANCH="chore/standard-ci-$(date +%Y%m%d)"

for slug in "$@"; do
  owner="${slug%%/*}"
  name="${slug##*/}"
  dir="$WORKDIR/$name"
  echo "=== $slug ==="
  if [[ -d "$dir/.git" ]]; then
    git -C "$dir" fetch origin
    git -C "$dir" checkout main 2>/dev/null || git -C "$dir" checkout master
    git -C "$dir" pull --ff-only
  else
    gh repo clone "$slug" "$dir" -- --depth 1
  fi

  # Detect stack
  if [[ -f "$dir/pyproject.toml" || -f "$dir/setup.py" ]]; then
    "$KIT_ROOT/scripts/bootstrap-consumer-workflow.sh" "$dir" python
  elif [[ -f "$dir/package.json" ]]; then
    "$KIT_ROOT/scripts/bootstrap-consumer-workflow.sh" "$dir" node
  else
    echo "  skip: unknown stack (add workflow manually)"
    continue
  fi

  git -C "$dir" checkout -b "$BRANCH" 2>/dev/null || git -C "$dir" checkout "$BRANCH"
  git -C "$dir" add .github/workflows/
  if git -C "$dir" diff --cached --quiet; then
    echo "  no workflow changes"
    continue
  fi
  git -C "$dir" commit -m "chore(ci): add reusable workflow consumer + dependency review"
  git -C "$dir" push -u origin "$BRANCH"
  gh pr create --repo "$slug" --head "$BRANCH" --title "chore(ci): standard GitHub Actions" \
    --body "Adds ci.yml + dependency-review.yml using jmjava/github-actions reusable workflows. Publish that repo first."
  echo "  opened PR on $slug"
done

echo "Done. Ensure jmjava/github-actions exists with ci-automation-kit/.github/workflows/*"