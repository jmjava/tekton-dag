# GitHub CI automation kit (jmjava / menkelabs)

Reusable workflows and thin consumer templates modeled after **tekton-dag** (`local-regression`, `dependency-review`, concurrency, scheduled deeper checks).

## 1. Publish reusable workflows (one-time)

Create a **public** repo (recommended: `jmjava/github-actions`) and copy this `ci-automation-kit/` tree into it.

Enable **Settings → Actions → General → Access**: “Accessible from repositories in the `jmjava` organization” (repeat for `menkelabs` if needed).

## 2. Wire a consumer repo

See `examples/slm-test-gen-ci.yml`.

## 3. Bootstrap

```bash
./ci-automation-kit/scripts/bootstrap-consumer-workflow.sh /path/to/repo python
```

## 4. Grant Cursor push access

https://github.com/apps/cursor/installations/new — include target repos so Cloud Agents can open PRs.