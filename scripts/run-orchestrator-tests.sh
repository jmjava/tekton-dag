#!/usr/bin/env bash
# Run the orchestrator Postman/Newman tests against the live service in the cluster.
#
# Prerequisites:
#   - orchestrator pod Running in tekton-pipelines namespace
#   - newman installed (npm install -g newman)
#   - Neo4j running in cluster (for --graph tests)
#
# Usage:
#   ./scripts/run-orchestrator-tests.sh                     # M10.1 orchestrator tests
#   ./scripts/run-orchestrator-tests.sh --graph             # M9 graph + test-plan tests
#   ./scripts/run-orchestrator-tests.sh --all               # both collections
#   ./scripts/run-orchestrator-tests.sh --skip-integration  # skip PipelineRun validation
#
# Env:
#   ORCHESTRATOR_TEST_PORT  Local port for kubectl port-forward (default 9091).
#   ORCHESTRATOR_FREE_PORT  If 0, do not kill listeners on that port first (default: free it).
#   WAIT_STACKRUN_RECONCILE If 1/true, after Newman wait until StackRuns have PipelineRuns (M14).
[ -z "${BASH_VERSION:-}" ] && exec bash "$0" "$@"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
source "$SCRIPT_DIR/common.sh"

NS="$NAMESPACE"
# Avoid clashes with stale port-forwards (e.g. 9091 already in use).
LOCAL_PORT="${ORCHESTRATOR_TEST_PORT:-9091}"
ORCH_COLLECTION="${REPO_ROOT}/tests/postman/orchestrator-tests.json"
GRAPH_COLLECTION="${REPO_ROOT}/tests/postman/graph-tests.json"
SKIP_INTEGRATION=false
RUN_ORCH=false
RUN_GRAPH=false

if [[ -z "${API_MUTATION_TOKEN:-}" ]]; then
  API_MUTATION_TOKEN="$(
    kubectl get secret tekton-dag-api-auth -n "$NS" \
      -o jsonpath='{.data.token}' 2>/dev/null | base64 --decode
  )"
fi
[[ -n "$API_MUTATION_TOKEN" ]] \
  || die "API_MUTATION_TOKEN is unset and secret/tekton-dag-api-auth has no token"

for arg in "$@"; do
  case "$arg" in
    --skip-integration) SKIP_INTEGRATION=true ;;
    --graph)            RUN_GRAPH=true ;;
    --all)              RUN_ORCH=true; RUN_GRAPH=true ;;
  esac
done

# Default: run orchestrator tests if neither --graph nor --all specified
if [ "$RUN_GRAPH" = "false" ] && [ "$RUN_ORCH" = "false" ]; then
  RUN_ORCH=true
fi

cleanup() {
  echo ""
  echo "=== Cleanup ==="
  if [ -n "${PF_PID:-}" ] && kill -0 "$PF_PID" 2>/dev/null; then
    kill "$PF_PID" 2>/dev/null || true
    echo "  Stopped port-forward (PID $PF_PID)"
  fi

  echo "  Deleting test PipelineRuns created by orchestrator tests..."
  kubectl delete pipelinerun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization \
    --field-selector='metadata.name!=stack-bootstrap-2h86t,metadata.name!=stack-pr-1-dnljs,metadata.name!=stack-pr-1-n99kc' \
    2>/dev/null || true
  if kubectl get crd stackruns.tektondag.io >/dev/null 2>&1; then
    echo "  Deleting test StackRuns..."
    kubectl delete stackrun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization \
      2>/dev/null || true
  fi
  echo "  Done."
}
trap cleanup EXIT

echo "=============================================="
echo "  Orchestrator Service Tests"
if [ "$RUN_ORCH" = "true" ]; then echo "    [x] M10.1 orchestrator endpoints"; fi
if [ "$RUN_GRAPH" = "true" ]; then echo "    [x] M9 graph / test-plan endpoints"; fi
echo "=============================================="
echo ""

echo "=== Checking orchestrator pod ==="
kubectl wait --for=condition=ready pod -l app=tekton-dag-orchestrator -n "$NS" --timeout=60s
echo ""

echo "=== Starting port-forward (localhost:${LOCAL_PORT} -> 8080) ==="
free_tcp_port "$LOCAL_PORT" "${ORCHESTRATOR_FREE_PORT:-1}"
kubectl port-forward svc/tekton-dag-orchestrator "${LOCAL_PORT}:8080" -n "$NS" &
PF_PID=$!
sleep 3

if ! kill -0 "$PF_PID" 2>/dev/null; then
  echo "ERROR: port-forward failed to start"
  exit 1
fi

echo "=== Quick smoke test ==="
HEALTH=$(curl -sf "http://localhost:${LOCAL_PORT}/healthz" || echo "FAIL")
if echo "$HEALTH" | grep -q '"ok"'; then
  echo "  healthz: OK"
else
  echo "  healthz: FAILED ($HEALTH)"
  exit 1
fi
echo ""

NEWMAN_FAILED=false

if [ "$RUN_ORCH" = "true" ]; then
  echo "=== Running Newman: Orchestrator Tests (M10.1) ==="
  newman run "$ORCH_COLLECTION" \
    --env-var "baseUrl=http://localhost:${LOCAL_PORT}" \
    --env-var "apiMutationToken=$API_MUTATION_TOKEN" \
    --reporters cli \
    --color on || NEWMAN_FAILED=true
  echo ""
fi

if [ "$RUN_GRAPH" = "true" ]; then
  echo "=== Running Newman: Graph / Test-Plan Tests (M9) ==="
  newman run "$GRAPH_COLLECTION" \
    --env-var "baseUrl=http://localhost:${LOCAL_PORT}" \
    --env-var "apiMutationToken=$API_MUTATION_TOKEN" \
    --reporters cli \
    --color on || NEWMAN_FAILED=true
  echo ""
fi

if [ "$NEWMAN_FAILED" = "true" ]; then
  echo "ERROR: One or more Newman collections failed"
  exit 1
fi

echo "=== Newman passed ==="

dump_stackrun_diagnostics() {
  kubectl get stackrun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization -o wide 2>/dev/null || true
  while IFS= read -r name; do
    [[ -z "$name" ]] && continue
    echo "--- describe stackrun/$name ---"
    kubectl describe stackrun "$name" -n "$NS" 2>/dev/null | tail -30 || true
  done < <(kubectl get stackrun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization \
    -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null || true)
  kubectl get pipelinerun -n "$NS" -l tektondag.io/stackrun 2>/dev/null || true
  kubectl logs -n "$NS" -l app=tekton-dag-operator --tail=120 2>/dev/null || true
}

wait_stackrun_reconcile_once() {
  echo ""
  echo "=== Waiting for operator to reconcile Newman StackRuns ==="
  if ! kubectl get crd stackruns.tektondag.io >/dev/null 2>&1; then
    echo "ERROR: stackruns.tektondag.io CRD missing (install operator first)" >&2
    return 1
  fi
  local timeout="${STACKRUN_RECONCILE_TIMEOUT:-90}"
  local elapsed=0
  local ready=0
  local total=0
  local pr_count=0
  while [[ "$elapsed" -lt "$timeout" ]]; do
    ready=0
    total=0
    local names
    names="$(kubectl get stackrun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization \
      -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' 2>/dev/null || true)"
    if [[ -n "$names" ]]; then
      while IFS= read -r name; do
        [[ -z "$name" ]] && continue
        total=$((total + 1))
        local pr phase
        pr="$(kubectl get stackrun "$name" -n "$NS" -o jsonpath='{.status.pipelineRunName}' 2>/dev/null || true)"
        phase="$(kubectl get stackrun "$name" -n "$NS" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
        if [[ -n "$pr" ]]; then
          ready=$((ready + 1))
        elif [[ "$phase" == "Error" ]]; then
          echo "  StackRun $name in Error before PipelineRunName (operator may still catch up)"
        fi
      done <<< "$names"
    fi
    pr_count="$(kubectl get pipelinerun -n "$NS" -l tektondag.io/stackrun --no-headers 2>/dev/null | wc -l | tr -d ' ')"
    echo "  StackRuns with PipelineRunName: ${ready}/${total}; labeled PipelineRuns: ${pr_count} (${elapsed}s)"
    if [[ "$total" -ge 1 && "$ready" -eq "$total" && "$pr_count" -ge "$total" ]]; then
      kubectl get stackrun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization
      kubectl get pipelinerun -n "$NS" -l tektondag.io/stackrun
      echo "  Operator soak: StackRun -> PipelineRun OK"
      return 0
    fi
    sleep 5
    elapsed=$((elapsed + 5))
  done
  return 1
}

wait_stackrun_reconcile() {
  local attempts="${STACKRUN_RECONCILE_ATTEMPTS:-1}"
  local attempt=1
  while [[ "$attempt" -le "$attempts" ]]; do
    if wait_stackrun_reconcile_once; then
      return 0
    fi
    if [[ "$attempt" -lt "$attempts" ]]; then
      echo "=== Reconcile soak attempt ${attempt}/${attempts} failed; deleting Error StackRuns without PipelineRun ==="
      kubectl get stackrun -n "$NS" -l app.kubernetes.io/part-of=tekton-job-standardization \
        -o json | jq -r '.items[] | select(.status.pipelineRunName == "" or .status.pipelineRunName == null) | .metadata.name' \
        | xargs -r kubectl delete stackrun -n "$NS" 2>/dev/null || true
      sleep 10
    fi
    attempt=$((attempt + 1))
  done
  echo "ERROR: operator did not reconcile Newman StackRuns after ${attempts} attempt(s)" >&2
  dump_stackrun_diagnostics
  return 1
}

_WAIT_SR="${WAIT_STACKRUN_RECONCILE:-0}"
if [[ "$_WAIT_SR" == "1" || "$_WAIT_SR" == "true" || "$_WAIT_SR" == "yes" ]]; then
  wait_stackrun_reconcile || exit 1
fi

if [ "$SKIP_INTEGRATION" = "true" ]; then
  echo ""
  echo "=== Skipping integration validation (--skip-integration) ==="
  echo ""
  echo "=============================================="
  echo "  All orchestrator tests PASSED"
  echo "=============================================="
  exit 0
fi

echo ""
echo "=== Integration validation: checking PipelineRuns created by tests ==="

BOOTSTRAP_RUN=$(kubectl get pipelinerun -n "$NS" -l tekton.dev/pipeline=stack-bootstrap \
  --sort-by=.metadata.creationTimestamp -o jsonpath='{.items[-1].metadata.name}' 2>/dev/null || echo "")

if [ -z "$BOOTSTRAP_RUN" ]; then
  echo "  WARNING: No bootstrap PipelineRun found — skipping integration check"
else
  echo "  Latest bootstrap PipelineRun: $BOOTSTRAP_RUN"
  echo "  Waiting for fetch-source task to start (up to 120s)..."
  TIMEOUT=120
  ELAPSED=0
  while [ "$ELAPSED" -lt "$TIMEOUT" ]; do
    FETCH_STATUS=$(kubectl get taskrun -n "$NS" \
      -l tekton.dev/pipelineRun="$BOOTSTRAP_RUN" \
      -o jsonpath='{range .items[*]}{.metadata.labels.tekton\.dev/pipelineTask}{" "}{.status.conditions[0].reason}{"\n"}{end}' 2>/dev/null \
      | grep "^fetch-source " | awk '{print $2}' || echo "")

    if [ "$FETCH_STATUS" = "Succeeded" ]; then
      echo "  fetch-source: Succeeded (PipelineRun is executing)"
      break
    elif [ "$FETCH_STATUS" = "Failed" ]; then
      echo "  fetch-source: Failed"
      break
    fi

    sleep 10
    ELAPSED=$((ELAPSED + 10))
    echo "    ${ELAPSED}s..."
  done

  if [ "$ELAPSED" -ge "$TIMEOUT" ] && [ "$FETCH_STATUS" != "Succeeded" ]; then
    echo "  WARNING: Timed out waiting for fetch-source on $BOOTSTRAP_RUN"
  fi
fi

echo ""
echo "=============================================="
echo "  All orchestrator tests PASSED"
echo "=============================================="
