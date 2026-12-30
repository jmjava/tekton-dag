# Local setup (your Mac / Linux workstation)

Run these on **your machine**, not in chat. Tokens stay in a local file or keychain — never commit them.

## Quick start

```bash
cd ci-automation-kit/local-setup
chmod +x *.sh
./reset-broad-repo-token.sh          # interactive: paste PAT once, validated locally
./verify-github-access.sh            # smoke test jmjava + menkelabs
./install-cursor-env-install-snippet.sh   # prints install block for environment.json
```

After `reset-broad-repo-token.sh`, follow the printed link to paste the same value into **Cursor → Cloud Agents → your Environment → Secrets** (`BROAD_REPO_TOKEN`, optional `GH_TOKEN` / `GITHUB_TOKEN`).

## What is *not* scriptable

- **Cursor Cloud Environment secrets** have no public CLI/API. You paste once in the dashboard (the reset script can open the URL and copy the token to clipboard on macOS).

## Bootstrap CI on many repos

```bash
export GH_TOKEN="$(cat ~/.config/jmjava/broad_repo_token)"   # created by reset script
./bootstrap-ci-on-repos.sh jmjava/slm-test-gen jmjava/devguard
```

Requires publishing `jmjava/github-actions` from `../` first, or edit consumer workflows to match your reusable-workflow repo.