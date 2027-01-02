"""Flask route tests with mocked k8s_client, pipelinerun builder, and graph_client."""

import json
from unittest.mock import patch


def test_healthz(client):
    rv = client.get("/healthz")
    assert rv.status_code == 200
    assert rv.get_json() == {"status": "ok"}


def test_readyz_reports_stack_count(client, flask_app):
    flask_app.config["RESOLVER"].list_stacks.return_value = [{"stack_file": "a"}, {"stack_file": "b"}]
    rv = client.get("/readyz")
    assert rv.status_code == 200
    body = rv.get_json()
    assert body["status"] == "ok"
    assert body["stacks_loaded"] == 2


def test_api_stacks(client, flask_app):
    stacks = [{"stack_file": "stacks/x.yaml", "name": "X", "description": "", "apps": []}]
    flask_app.config["RESOLVER"].list_stacks.return_value = stacks
    rv = client.get("/api/stacks")
    assert rv.status_code == 200
    assert rv.get_json() == stacks


def test_api_teams(client, flask_app):
    teams = {"t1": {"repos": ["a"]}}
    flask_app.config["RESOLVER"].list_teams.return_value = teams
    rv = client.get("/api/teams")
    assert rv.status_code == 200
    assert rv.get_json() == teams


@patch("routes.k8s_client.list_stackruns")
def test_api_runs_summarizes_stackruns(mock_list, client, flask_app):
    mock_list.return_value = [
        {
            "metadata": {
                "name": "stackrun-pr-1",
                "creationTimestamp": "2024-01-01T00:00:00Z",
            },
            "spec": {"mode": "pr"},
            "status": {"phase": "Succeeded", "pipelineRunName": "stackrun-pr-1"},
        },
        {
            "metadata": {
                "name": "stackrun-pr-2",
                "creationTimestamp": "",
            },
            "spec": {},
            "status": {},
        },
    ]
    rv = client.get("/api/runs?limit=10")
    assert rv.status_code == 200
    mock_list.assert_called_once_with(namespace=flask_app.config["NAMESPACE"], limit=10)
    data = rv.get_json()
    assert data[0]["name"] == "stackrun-pr-1"
    assert data[0]["pipeline"] == "pr"
    assert data[0]["status"] == "Succeeded"
    assert data[0]["pipelinerun"] == "stackrun-pr-1"
    assert data[1]["status"] == "Unknown"


def _created_spec(mock_create):
    return mock_create.call_args.args[0]["spec"]


@patch("routes.k8s_client.create_stackrun")
def test_api_run_pr_success(mock_create, client):
    mock_create.return_value = "run-created"
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "pr",
                "changed_app": "fe",
                "pr_number": 42,
                "git_revision": "topic",
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200
    assert rv.get_json() == {
        "status": "created",
        "stackrun": "run-created",
        "pipelinerun": "run-created",
        "mode": "pr",
    }
    mock_create.assert_called_once()
    spec = _created_spec(mock_create)
    assert spec["mode"] == "pr"
    assert spec["changedApp"] == "fe"
    assert spec["prNumber"] == 42
    assert spec["gitRevision"] == "topic"


@patch("routes.k8s_client.create_stackrun")
def test_api_run_pr_missing_changed_app(mock_create, client):
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "pr", "pr_number": 1}),
        content_type="application/json",
    )
    assert rv.status_code == 400
    assert "changed_app" in rv.get_json()["error"]
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_api_run_pr_missing_pr_number(mock_create, client):
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "pr", "changed_app": "fe"}),
        content_type="application/json",
    )
    assert rv.status_code == 400
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_api_run_merge_success(mock_create, client):
    mock_create.return_value = "merge-run"
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "merge", "changed_app": "api"}),
        content_type="application/json",
    )
    assert rv.status_code == 200
    assert rv.get_json()["mode"] == "merge"
    assert rv.get_json()["stackrun"] == "merge-run"
    assert _created_spec(mock_create)["changedApp"] == "api"


@patch("routes.k8s_client.create_stackrun")
def test_api_run_merge_missing_changed_app(mock_create, client):
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "merge"}),
        content_type="application/json",
    )
    assert rv.status_code == 400
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_api_run_bootstrap_mode(mock_create, client):
    mock_create.return_value = "boot-1"
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "bootstrap"}),
        content_type="application/json",
    )
    assert rv.status_code == 200
    assert rv.get_json()["mode"] == "bootstrap"
    assert _created_spec(mock_create)["mode"] == "bootstrap"


@patch("routes.k8s_client.create_stackrun")
def test_api_bootstrap_route(mock_create, client):
    mock_create.return_value = "boot-2"
    rv = client.post("/api/bootstrap", data=json.dumps({}), content_type="application/json")
    assert rv.status_code == 200
    body = rv.get_json()
    assert body["status"] == "created"
    assert body["mode"] == "bootstrap"
    assert body["stackrun"] == "boot-2"


@patch("routes.k8s_client.create_stackrun")
def test_api_run_k8s_failure(mock_create, client):
    mock_create.side_effect = RuntimeError("apiserver down")
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "pr", "changed_app": "x", "pr_number": 1}),
        content_type="application/json",
    )
    assert rv.status_code == 500
    assert "apiserver down" in rv.get_json()["error"]


@patch("routes.k8s_client.create_stackrun")
def test_webhook_ignores_non_pull_request(mock_create, client):
    rv = client.post(
        "/webhook/github",
        data=json.dumps({"action": "created"}),
        content_type="application/json",
        headers={"X-GitHub-Event": "issue"},
    )
    assert rv.status_code == 200
    assert rv.get_json()["status"] == "ignored"
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_webhook_unknown_repo_ignored(mock_create, client, flask_app):
    flask_app.config["RESOLVER"].resolve_repo.return_value = None
    payload = _pr_payload("opened", repo_name="unknown-repo", pr_number=7)
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 200
    assert "unknown repo" in rv.get_json()["reason"]
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_webhook_opened_creates_pr(mock_create, client, flask_app):
    flask_app.config["RESOLVER"].resolve_repo.return_value = {
        "stack_file": "stacks/s.yaml",
        "app_name": "fe",
        "repo": "org/fe",
    }
    mock_create.return_value = "webhook-pr"
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=3, head_sha="abc123")
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 200
    assert rv.get_json()["pipelinerun"] == "webhook-pr"
    assert rv.get_json()["stackrun"] == "webhook-pr"
    spec = _created_spec(mock_create)
    assert spec["changedApp"] == "fe"
    assert spec["prNumber"] == 3
    assert '"fe"' in spec["appRevisions"] and "abc123" in spec["appRevisions"]


@patch("routes.k8s_client.create_stackrun")
def test_webhook_synchronize_creates_pr(mock_create, client, flask_app):
    mock_create.return_value = "sync-run"
    payload = _pr_payload("synchronize", repo_name="demo-fe", pr_number=9, head_sha="sha")
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 200
    assert _created_spec(mock_create)["prNumber"] == 9


@patch("routes.k8s_client.create_stackrun")
def test_webhook_closed_merged_creates_merge(mock_create, client):
    mock_create.return_value = "merge-run"
    payload = _pr_payload(
        "closed",
        repo_name="demo-fe",
        pr_number=2,
        merged=True,
    )
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 200
    assert rv.get_json()["mode"] == "merge"
    assert _created_spec(mock_create)["gitRevision"] == "main"


@patch("routes.k8s_client.create_stackrun")
def test_webhook_closed_not_merged_ignored(mock_create, client):
    payload = _pr_payload("closed", repo_name="demo-fe", pr_number=2, merged=False)
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 200
    assert rv.get_json()["status"] == "ignored"
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_webhook_pr_create_failure_500(mock_create, client):
    mock_create.side_effect = OSError("network")
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=1, head_sha="s")
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 500


def test_api_reload(client, flask_app):
    resolver = flask_app.config["RESOLVER"]
    resolver.list_stacks.return_value = [{"stack_file": "a"}]
    rv = client.post("/api/reload")
    assert rv.status_code == 200
    body = rv.get_json()
    assert body["status"] == "reloaded"
    assert body["stacks"] == 1
    resolver.reload.assert_called_once()


@patch("routes.graph_client.query_test_plan")
def test_api_test_plan_missing_app(mock_query, client):
    rv = client.get("/api/test-plan")
    assert rv.status_code == 400
    mock_query.assert_not_called()


@patch("routes.graph_client.query_test_plan")
def test_api_test_plan_success(mock_query, client):
    mock_query.return_value = {"tests": [], "message": "ok"}
    rv = client.get("/api/test-plan?app=demo-fe&radius=2")
    assert rv.status_code == 200
    mock_query.assert_called_once_with("demo-fe", radius=2)


@patch("routes.graph_client.query_test_plan")
def test_api_test_plan_graph_error(mock_query, client):
    mock_query.side_effect = ValueError("neo4j unavailable")
    rv = client.get("/api/test-plan?app=x")
    assert rv.status_code == 500
    assert "neo4j unavailable" in rv.get_json()["error"]


@patch("routes.graph_client.ingest_from_file")
def test_api_graph_ingest_fixture_file(mock_ingest, client):
    mock_ingest.return_value = 5
    rv = client.post(
        "/api/graph/ingest",
        data=json.dumps({"fixture_file": "/tmp/t.json"}),
        content_type="application/json",
    )
    assert rv.status_code == 200
    assert rv.get_json() == {"status": "ingested", "traces": 5}
    mock_ingest.assert_called_once_with("/tmp/t.json")


@patch("routes.graph_client.ingest_traces")
@patch("routes.graph_client.create_constraints")
@patch("routes.graph_client.clear_graph")
def test_api_graph_ingest_traces(mock_clear, mock_constraints, mock_ingest, client):
    traces = [{"test_id": "t1", "spans": []}]
    rv = client.post(
        "/api/graph/ingest",
        data=json.dumps({"traces": traces}),
        content_type="application/json",
    )
    assert rv.status_code == 200
    assert rv.get_json()["traces"] == 1
    mock_clear.assert_called_once()
    mock_constraints.assert_called_once()
    mock_ingest.assert_called_once_with(traces)


def test_api_graph_ingest_neither_key(client):
    rv = client.post(
        "/api/graph/ingest",
        data=json.dumps({"other": 1}),
        content_type="application/json",
    )
    assert rv.status_code == 400


@patch("routes.graph_client.ingest_from_file")
def test_api_graph_ingest_exception(mock_ingest, client):
    mock_ingest.side_effect = OSError("bad file")
    rv = client.post(
        "/api/graph/ingest",
        data=json.dumps({"fixture_file": "x"}),
        content_type="application/json",
    )
    assert rv.status_code == 500


@patch("routes.graph_client.graph_stats")
def test_api_graph_stats_ok(mock_stats, client):
    mock_stats.return_value = {"services": 1, "tests": 2, "touches_edges": 3, "calls_edges": 4}
    rv = client.get("/api/graph/stats")
    assert rv.status_code == 200
    assert rv.get_json()["services"] == 1


@patch("routes.graph_client.graph_stats")
def test_api_graph_stats_error(mock_stats, client):
    mock_stats.side_effect = RuntimeError("down")
    rv = client.get("/api/graph/stats")
    assert rv.status_code == 500


def test_create_app_defaults(monkeypatch, tmp_path):
    monkeypatch.delenv("NAMESPACE", raising=False)
    monkeypatch.setenv("STACKS_DIR", str(tmp_path))
    monkeypatch.setenv("TEAMS_DIR", str(tmp_path))
    from app import create_app

    app = create_app()
    assert app.config["NAMESPACE"] == "tekton-pipelines"
    assert "RESOLVER" in app.config
    assert app.config["RESOLVER"] is not None


def test_create_app_authenticates_mutations_but_not_reads(monkeypatch, tmp_path):
    monkeypatch.setenv("STACKS_DIR", str(tmp_path))
    monkeypatch.setenv("TEAMS_DIR", str(tmp_path))
    monkeypatch.setenv("API_MUTATION_TOKEN", "test-mutation-token")
    from app import create_app

    test_client = create_app().test_client()

    assert test_client.get("/api/stacks").status_code == 200
    assert test_client.post("/api/run", json={}).status_code == 401
    assert (
        test_client.post(
            "/api/run",
            headers={"Authorization": "Bearer wrong-token"},
            json={},
        ).status_code
        == 401
    )
    # The valid credential reaches route validation instead of the auth guard.
    assert (
        test_client.post(
            "/api/run",
            headers={"Authorization": "Bearer test-mutation-token"},
            json={},
        ).status_code
        == 400
    )


def test_create_app_mutations_fail_closed_without_token(monkeypatch, tmp_path):
    monkeypatch.setenv("STACKS_DIR", str(tmp_path))
    monkeypatch.setenv("TEAMS_DIR", str(tmp_path))
    monkeypatch.delenv("API_MUTATION_TOKEN", raising=False)
    from app import create_app

    response = create_app().test_client().post("/api/run", json={})
    assert response.status_code == 503
    assert "not configured" in response.get_json()["error"]


def test_create_app_env_overrides(monkeypatch, tmp_path):
    monkeypatch.setenv("NAMESPACE", "prod")
    monkeypatch.setenv("MAX_PARALLEL_BUILDS", "12")
    monkeypatch.setenv("IMAGE_REGISTRY", "my.registry")
    monkeypatch.setenv("STACKS_DIR", str(tmp_path))
    monkeypatch.setenv("TEAMS_DIR", str(tmp_path))
    monkeypatch.setenv("PIPELINE_TIMEOUT", "90m")
    monkeypatch.setenv("MAX_RETRIES", "3")
    from app import create_app

    app = create_app()
    assert app.config["NAMESPACE"] == "prod"
    assert app.config["MAX_PARALLEL_BUILDS"] == 12
    assert app.config["IMAGE_REGISTRY"] == "my.registry"
    assert app.config["PIPELINE_TIMEOUT"] == "90m"
    assert app.config["MAX_RETRIES"] == 3


@patch("routes.k8s_client.create_stackrun")
def test_api_run_promote_success(mock_create, client):
    mock_create.return_value = "promote-1"
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "promote",
                "release_version": "0.1.0",
                "target_environment": "staging",
                "changed_app": "demo-fe",
                "target_registry": "reg:5001",
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200
    assert rv.get_json()["mode"] == "promote"
    spec = _created_spec(mock_create)
    assert spec["releaseVersion"] == "0.1.0"
    assert spec["changedApp"] == "demo-fe"


@patch("routes.k8s_client.create_stackrun")
def test_api_run_promote_with_approval(mock_create, client):
    mock_create.return_value = "promote-approved"
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "promote",
                "release_version": "0.1.0",
                "target_environment": "production",
                "changed_app": "demo-fe",
                "require_approval": True,
                "approved_by": "alice@example.com",
                "timeout": "30m",
                "max_retries": 1,
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200
    spec = _created_spec(mock_create)
    assert spec["requireApproval"] is True
    assert spec["approvedBy"] == "alice@example.com"
    assert spec["timeout"] == "30m"
    assert spec["maxRetries"] == 1


@patch("routes.k8s_client.create_stackrun")
def test_api_run_pr_forwards_reliability(mock_create, client):
    mock_create.return_value = "pr-rel"
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "pr",
                "changed_app": "fe",
                "pr_number": 7,
                "timeout": "15m",
                "max_retries": 0,
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200
    spec = _created_spec(mock_create)
    assert spec["timeout"] == "15m"
    assert spec["maxRetries"] == 0


@patch("routes.k8s_client.create_stackrun")
def test_api_run_promote_requires_fields(mock_create, client):
    rv = client.post(
        "/api/run",
        data=json.dumps({"mode": "promote", "release_version": "0.1.0"}),
        content_type="application/json",
    )
    assert rv.status_code == 400
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_api_run_promote_requires_changed_app(mock_create, client):
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "promote",
                "release_version": "0.1.0",
                "target_environment": "staging",
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 400
    assert "changed_app" in rv.get_json()["error"]
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_api_run_invalid_max_retries_falls_back_to_config(mock_create, client, flask_app):
    mock_create.return_value = "stackrun-pr-retries"
    flask_app.config["MAX_RETRIES"] = 2
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "pr",
                "changed_app": "demo-fe",
                "pr_number": 7,
                "max_retries": "nope",
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200, rv.get_json()
    spec = _created_spec(mock_create)
    assert spec["maxRetries"] == 2


@patch("routes.k8s_client.create_stackrun")
def test_api_run_promote_without_approved_by_is_pending_approval(mock_create, client):
    """require_approval without approved_by creates a StackRun; operator waits."""
    mock_create.return_value = "stackrun-promote-wait"
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "promote",
                "release_version": "0.1.0",
                "target_environment": "production",
                "changed_app": "demo-fe",
                "require_approval": True,
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200, rv.get_json()
    spec = _created_spec(mock_create)
    assert spec["requireApproval"] is True
    assert "approvedBy" not in spec


@patch("routes.k8s_client.create_stackrun")
def test_webhook_rejects_invalid_signature(mock_create, client, flask_app):
    flask_app.config["WEBHOOK_SECRET"] = "s3cr3t"
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=1)
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={
            "X-GitHub-Event": "pull_request",
            "X-Hub-Signature-256": "sha256=00",
        },
    )
    assert rv.status_code == 401
    mock_create.assert_not_called()


@patch("routes.k8s_client.get_secret_data")
@patch("routes.k8s_client.create_stackrun")
def test_webhook_fail_closed_when_named_secret_lookup_fails(
    mock_create, mock_get_secret, client, flask_app
):
    flask_app.config["WEBHOOK_SECRET"] = ""
    flask_app.config["WEBHOOK_SECRET_NAME"] = "github-webhook-secret"
    mock_get_secret.side_effect = RuntimeError("apiserver unreachable")
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=1)
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 503
    assert "webhook secret" in rv.get_json()["error"]
    mock_create.assert_not_called()


@patch("routes.k8s_client.get_secret_data")
@patch("routes.k8s_client.create_stackrun")
def test_webhook_fail_closed_when_named_secret_missing(
    mock_create, mock_get_secret, client, flask_app
):
    flask_app.config["WEBHOOK_SECRET"] = ""
    flask_app.config["WEBHOOK_SECRET_NAME"] = "github-webhook-secret"
    mock_get_secret.return_value = None
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=1)
    rv = client.post(
        "/webhook/github",
        data=json.dumps(payload),
        content_type="application/json",
        headers={"X-GitHub-Event": "pull_request"},
    )
    assert rv.status_code == 503
    assert "webhook secret not found" in rv.get_json()["error"]
    mock_create.assert_not_called()


@patch("routes.k8s_client.create_stackrun")
def test_webhook_accepts_valid_signature(mock_create, client, flask_app):
    import webhook_auth

    flask_app.config["WEBHOOK_SECRET"] = "s3cr3t"
    mock_create.return_value = "signed-pr"
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=1, head_sha="abc")
    body = json.dumps(payload).encode("utf-8")
    sig = webhook_auth.compute_signature("s3cr3t", body)
    rv = client.post(
        "/webhook/github",
        data=body,
        content_type="application/json",
        headers={
            "X-GitHub-Event": "pull_request",
            "X-Hub-Signature-256": sig,
        },
    )
    assert rv.status_code == 200
    assert rv.get_json()["pipelinerun"] == "signed-pr"


@patch("routes.k8s_client.get_secret_data")
@patch("routes.k8s_client.create_stackrun")
def test_webhook_accepts_valid_signature_from_named_secret(
    mock_create, mock_get_secret, client, flask_app
):
    import webhook_auth

    flask_app.config["WEBHOOK_SECRET"] = ""
    flask_app.config["WEBHOOK_SECRET_NAME"] = "github-webhook-secret"
    mock_get_secret.return_value = {"secret": "from-k8s"}
    mock_create.return_value = "named-secret-pr"
    payload = _pr_payload("opened", repo_name="demo-fe", pr_number=1, head_sha="abc")
    body = json.dumps(payload).encode("utf-8")
    sig = webhook_auth.compute_signature("from-k8s", body)
    rv = client.post(
        "/webhook/github",
        data=body,
        content_type="application/json",
        headers={
            "X-GitHub-Event": "pull_request",
            "X-Hub-Signature-256": sig,
        },
    )
    assert rv.status_code == 200
    assert rv.get_json()["pipelinerun"] == "named-secret-pr"
    mock_get_secret.assert_called()


@patch("routes.k8s_client.list_configmap_names")
@patch("routes.k8s_client.list_secret_names")
def test_injection_status_reports_missing_secret(
    mock_secrets, mock_cms, client, flask_app
):
    flask_app.config["RESOLVER"].find_app.return_value = {
        "stack_file": "stacks/demo.yaml",
        "app": {
            "name": "fe",
            "secrets": {"env-from": ["fe-db"]},
            "config": {"env-from": ["fe-config"]},
        },
    }
    mock_secrets.return_value = set()
    mock_cms.return_value = {"fe-config"}
    rv = client.get("/api/apps/fe/injection-status")
    assert rv.status_code == 200
    body = rv.get_json()
    assert body["ok"] is False
    assert body["stack_file"] == "stacks/demo.yaml"
    assert body["secrets"]["fe-db"] == "missing"
    assert body["configmaps"]["fe-config"] == "present"


def test_injection_status_unknown_app(client, flask_app):
    flask_app.config["RESOLVER"].find_app.return_value = None
    rv = client.get("/api/apps/nope/injection-status")
    assert rv.status_code == 404


@patch("routes.k8s_client.list_configmap_names")
@patch("routes.k8s_client.list_secret_names")
def test_injection_status_k8s_error_is_503(mock_secrets, mock_cms, client, flask_app):
    mock_secrets.side_effect = RuntimeError("rbac denied")
    rv = client.get("/api/apps/fe/injection-status")
    assert rv.status_code == 503
    assert "kubernetes lookup failed" in rv.get_json()["error"]


@patch("routes.k8s_client.create_stackrun")
def test_api_run_promote_resolves_registries_file(mock_create, client, flask_app):
    from pathlib import Path

    registries = Path(__file__).resolve().parents[2] / "stacks" / "registries.yaml"
    flask_app.config["REGISTRIES_FILE"] = str(registries)
    mock_create.return_value = "promote-from-file"
    rv = client.post(
        "/api/run",
        data=json.dumps(
            {
                "mode": "promote",
                "release_version": "0.1.0",
                "target_environment": "production",
                "changed_app": "demo-fe",
            }
        ),
        content_type="application/json",
    )
    assert rv.status_code == 200
    spec = _created_spec(mock_create)
    assert spec["targetRegistry"] == "localhost:5002"
    assert spec["credentialsSecret"] == "registry-prod-creds"


@patch("routes.k8s_client.list_configmap_names")
@patch("routes.k8s_client.list_secret_names")
def test_injection_status_with_real_stack_resolver(
    mock_secrets, mock_cms, client, flask_app, tmp_path
):
    """Regression: list_stacks summaries omit secrets; find_app must supply them."""
    from stack_resolver import StackResolver

    stacks = tmp_path / "stacks"
    stacks.mkdir()
    (stacks / "demo.yaml").write_text(
        "name: demo\n"
        "apps:\n"
        "  - name: demo-bff\n"
        "    repo: org/bff\n"
        "    role: middleware\n"
        "    secrets:\n"
        "      env-from: [demo-bff-db]\n"
        "    config:\n"
        "      env-from: [demo-bff-config]\n",
        encoding="utf-8",
    )
    flask_app.config["RESOLVER"] = StackResolver(
        stacks_dir=str(stacks), teams_dir=str(tmp_path / "noteams")
    )
    mock_secrets.return_value = set()
    mock_cms.return_value = {"demo-bff-config"}
    rv = client.get("/api/apps/demo-bff/injection-status")
    assert rv.status_code == 200
    body = rv.get_json()
    assert body["secrets"]["demo-bff-db"] == "missing"
    assert body["configmaps"]["demo-bff-config"] == "present"
    assert body["ok"] is False


def _pr_payload(action, repo_name, pr_number=1, head_sha="deadbeef", merged=False):
    return {
        "action": action,
        "number": pr_number,
        "pull_request": {
            "merged": merged,
            "head": {"sha": head_sha},
            "base": {
                "repo": {
                    "name": repo_name,
                    "ssh_url": f"git@github.com:org/{repo_name}.git",
                }
            },
        },
    }
