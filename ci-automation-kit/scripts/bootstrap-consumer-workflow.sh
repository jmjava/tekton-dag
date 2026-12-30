#!/usr/bin/env bash
set -euo pipefail
REPO_DIR="${1:?repo path}"
STACK="${2:?python|node}"
KIT="$(cd "$(dirname "$0")/.." && pwd)"
WF_DIR="$REPO_DIR/.github/workflows"
mkdir -p "$WF_DIR"

case "$STACK" in
  python)
    cp "$KIT/examples/consumer-python-ci.yml" "$WF_DIR/ci.yml"
    cp "$KIT/examples/consumer-dependency-review.yml" "$WF_DIR/dependency-review.yml"
    ;;
  node)
    cat >"$WF_DIR/ci.yml" <<'EOF'
name: ci
on:
  pull_request:
  push:
    branches: [main, master]
concurrency:
  group: ci-${{ github.workflow }}-${{ github.ref }}
  cancel-in-progress: true
jobs:
  test:
    uses: jmjava/github-actions/.github/workflows/reusable-node-ci.yml@main
    with:
      install-command: npm ci
      test-command: npm test
EOF
    cp "$KIT/examples/consumer-dependency-review.yml" "$WF_DIR/dependency-review.yml"
    ;;
  *)
    echo "unknown stack $STACK" >&2
    exit 1
    ;;
esac
chmod +x "$0"
echo "Wrote workflows under $WF_DIR (uses jmjava/github-actions — publish kit first)."