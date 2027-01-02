from pathlib import Path

from tekton_dag_common.baggage_contract import (
    apply_outgoing_headers,
    doctor_stack,
    emit_env,
    find_app,
    first_downstream_name,
    incoming_session,
    infer_role,
    load_stack_yaml,
    load_vectors,
    merge_baggage,
    outgoing_session,
    parse_baggage,
    propagation_inject_enabled,
    serialize_baggage,
    stack_propagation,
)

VECTORS = load_vectors()
ROOT = Path(__file__).resolve().parents[3]


def test_codec_vectors():
    for case in VECTORS["codec"]:
        name = case["name"]
        if name == "parse-empty":
            for raw in case["parse"]:
                assert parse_baggage(raw) == {}
        elif name.startswith("parse-"):
            assert parse_baggage(case["header"]) == case["expected"]
        elif name.startswith("merge-"):
            result = merge_baggage(case["existing"], case["key"], case["value"])
            if "equals" in case:
                assert result == case["equals"]
            for part in case.get("contains", []):
                assert part in result
            for part in case.get("excludes", []):
                assert part not in result
        elif name == "round-trip":
            assert serialize_baggage(parse_baggage(case["header"])) == case["header"]


def test_incoming_vectors_preserve_original_override():
    for case in VECTORS["resolveIncoming"]:
        got = incoming_session(
            case.get("role"),
            case.get("header"),
            case.get("cookie"),
            case.get("query"),
            case.get("sessionValue"),
            enabled=case.get("enabled", True),
        )
        assert got == case["expected"], case["name"]


def test_outgoing_vectors_never_rewrite():
    for case in VECTORS["resolveOutgoing"]:
        got = outgoing_session(case.get("role"), case.get("context"), case.get("sessionValue"))
        assert got == case["expected"], case["name"]


def test_apply_outgoing_copies_original_header():
    headers = apply_outgoing_headers(
        {"baggage": "traceId=abc"},
        role="forwarder",
        context_value="pr-42",
    )
    assert headers["x-dev-session"] == "pr-42"
    assert "dev-session=pr-42" in headers["baggage"]
    assert "traceId=abc" in headers["baggage"]


def test_infer_role_matches_resolve_stack():
    assert infer_role({"role": "frontend", "downstream": ["api"]}) == "originator"
    assert infer_role({"role": "middleware", "downstream": ["api"]}) == "forwarder"
    assert infer_role({"role": "persistence", "downstream": []}) == "terminal"
    assert infer_role({"propagation-role": "originator", "downstream": []}) == "originator"


def test_explicit_unknown_role_does_not_propagate():
    app = {
        "name": "fe",
        "role": "frontend",
        "downstream": ["api"],
        "propagation-role": "sidecar",
    }
    assert infer_role(app) == "unknown"
    assert incoming_session("unknown", header="pr-42", session_value="minted") is None
    assert outgoing_session("unknown", "pr-42", "minted") is None
    blank = {"role": "persistence", "downstream": [], "propagation-role": "  "}
    assert infer_role(blank) == "unknown"


def test_stack_one_emit_and_doctor():
    stack = load_stack_yaml(ROOT / "stacks" / "stack-one.yaml")
    assert stack is not None
    report = doctor_stack(stack, stack_label="stack-one")
    assert report["ok"]
    by_name = {c["app"]: c["role"] for c in report["apps"]}
    assert by_name == {
        "demo-fe": "originator",
        "release-lifecycle-demo": "forwarder",
        "demo-api": "terminal",
    }
    assert stack_propagation(stack)["header_name"] == "x-dev-session"
    fe = emit_env(
        {
            "role": "originator",
            "header_name": "x-dev-session",
            "baggage_key": "dev-session",
        },
        "vite",
    )
    assert "VITE_BAGGAGE_ROLE=originator" in fe
    k8s = emit_env(
        {
            "role": "forwarder",
            "header_name": "x-dev-session",
            "baggage_key": "dev-session",
        },
        "k8s",
    )
    assert "BAGGAGE_ENABLED" in k8s
    assert 'value: "forwarder"' in k8s
    fe_k8s = emit_env(
        {
            "role": "originator",
            "header_name": "x-dev-session",
            "baggage_key": "dev-session",
            "app": "demo-fe",
            "downstream_url": "http://release-lifecycle-demo",
            "enabled": "true",
        },
        "k8s",
    )
    assert "APP_NAME" in fe_k8s
    assert "DOWNSTREAM_URL" in fe_k8s
    assert "BFF_UPSTREAM" in fe_k8s
    assert find_app(stack, "demo-api")["name"] == "demo-api"


def test_originator_must_not_overwrite_incoming_pr_header():
    """The override for a container in the stack is the incoming value."""
    assert incoming_session("originator", header="pr-42", session_value="local-debug") == "pr-42"
    assert outgoing_session("originator", "pr-42", "local-debug") == "pr-42"


def test_propagation_inject_enabled_parses_string_flags():
    assert propagation_inject_enabled({}) is True
    assert propagation_inject_enabled({"propagation": {"enabled": False}}) is False
    for raw in ("false", "0", "no", "off", "OFF"):
        assert propagation_inject_enabled({"propagation": {"enabled": raw}}) is False, raw
    for raw in ("true", "1", "yes"):
        assert propagation_inject_enabled({"propagation": {"enabled": raw}}) is True, raw


def test_doctor_stack_rejects_invalid_propagation_role():
    report = doctor_stack(
        {
            "name": "broken",
            "apps": [
                {
                    "name": "fe",
                    "role": "frontend",
                    "downstream": ["api"],
                    "propagation-role": "sidecar",
                }
            ],
        }
    )
    assert report["ok"] is False
    assert any("invalid propagation-role" in err for err in report["errors"])


def test_first_downstream_name_accepts_string_or_list():
    assert first_downstream_name({"downstream": " demo-api "}) == "demo-api"
    assert first_downstream_name({"downstream": ["demo-api", "other"]}) == "demo-api"
    assert first_downstream_name({"downstream": []}) is None
    assert first_downstream_name({}) is None
