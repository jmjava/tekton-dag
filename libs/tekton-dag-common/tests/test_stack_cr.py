"""Stack YAML → Stack CR conversion."""

from tekton_dag_common.stack_cr import stack_ref_from_file, stack_yaml_to_cr
from tekton_dag_common.stackrun_builder import build_stackrun
from tekton_dag_common.team_cr import team_yaml_to_cr


def test_stack_ref_from_file():
    assert stack_ref_from_file("stacks/stack-one.yaml") == "stack-one"
    assert stack_ref_from_file("stack-two-vendor.yml") == "stack-two-vendor"


def test_stack_yaml_to_cr_uses_filename_when_yaml_name_differs():
    """stack-two-vendor.yaml declares name: stack-two; StackRuns use the file stem."""
    from pathlib import Path

    import yaml

    path = Path(__file__).resolve().parents[3] / "stacks" / "stack-two-vendor.yaml"
    doc = yaml.safe_load(path.read_text())
    cr = stack_yaml_to_cr(
        doc, namespace="tekton-pipelines", stack_file="stacks/stack-two-vendor.yaml"
    )
    assert cr["metadata"]["name"] == "stack-two-vendor"
    assert cr["spec"]["name"] == "stack-two"
    assert cr["spec"]["stackFile"] == "stacks/stack-two-vendor.yaml"
    sr = build_stackrun(
        mode="pr",
        stack_file="stacks/stack-two-vendor.yaml",
        changed_app="vendor-fe",
        pr_number=1,
    )
    assert sr["spec"]["stackRef"] == cr["metadata"]["name"]


def test_stack_yaml_to_cr_single_app_uses_filename_stem():
    from pathlib import Path

    import yaml

    path = Path(__file__).resolve().parents[3] / "stacks" / "single-app.yaml"
    doc = yaml.safe_load(path.read_text())
    cr = stack_yaml_to_cr(doc, stack_file="stacks/single-app.yaml")
    assert cr["metadata"]["name"] == "single-app"
    assert cr["spec"]["name"] == "standalone-api"


def test_stack_yaml_to_cr_stack_one():
    doc = {
        "name": "stack-one",
        "description": "demo",
        "propagation": {"header-name": "x-dev-session", "strategy": "w3c-baggage"},
        "defaults": {"namespace": "staging", "image-registry": "localhost:5000"},
        "apps": [
            {
                "name": "demo-fe",
                "repo": "jmjava/tekton-dag-vue-fe",
                "role": "frontend",
                "propagation-role": "originator",
                "build": {"tool": "npm", "node-version": "22", "build-command": "npm ci"},
                "downstream": ["demo-api"],
                "secrets": {"env-from": ["fe-secrets"]},
            },
            {
                "name": "demo-api",
                "repo": "jmjava/api",
                "role": "persistence",
                "propagation-role": "terminal",
                "build": {"tool": "maven", "java-version": "21", "build-command": "mvn -B"},
            },
        ],
    }
    cr = stack_yaml_to_cr(doc, namespace="tekton-pipelines", stack_file="stacks/stack-one.yaml")
    assert cr["kind"] == "Stack"
    assert cr["metadata"]["name"] == "stack-one"
    assert cr["spec"]["stackFile"] == "stacks/stack-one.yaml"
    assert cr["spec"]["propagation"]["headerName"] == "x-dev-session"
    assert cr["spec"]["defaults"]["imageRegistry"] == "localhost:5000"
    assert cr["spec"]["apps"][0]["propagationRole"] == "originator"
    assert cr["spec"]["apps"][0]["build"]["nodeVersion"] == "22"
    assert cr["spec"]["apps"][0]["secrets"]["envFrom"] == ["fe-secrets"]


def test_build_stackrun_sets_stack_ref():
    sr = build_stackrun(mode="bootstrap", stack_file="stacks/stack-one.yaml")
    assert sr["spec"]["stackRef"] == "stack-one"
    assert sr["spec"]["mode"] == "bootstrap"


def test_build_stackrun_promote_and_continue_fields():
    sr = build_stackrun(
        mode="promote",
        stack_file="stacks/stack-one.yaml",
        changed_app="demo-fe",
        release_version="1.2.3",
        target_environment="staging",
        require_approval=True,
        approved_by="alice",
        continue_from="stackrun-pr-abc",
        generate_name=True,
        namespace="team-ns",
    )
    assert sr["metadata"]["generateName"] == "stackrun-promote-"
    assert "name" not in sr["metadata"]
    assert sr["metadata"]["namespace"] == "team-ns"
    assert sr["spec"]["releaseVersion"] == "1.2.3"
    assert sr["spec"]["targetEnvironment"] == "staging"
    assert sr["spec"]["requireApproval"] is True
    assert sr["spec"]["approvedBy"] == "alice"
    assert sr["spec"]["continueFrom"] == "stackrun-pr-abc"
    assert sr["spec"]["changedApp"] == "demo-fe"


def test_build_stackrun_omits_blank_optional_fields():
    sr = build_stackrun(mode="pr", stack_ref="stack-one", pr_number=9, changed_app="demo-fe")
    spec = sr["spec"]
    assert spec["stackRef"] == "stack-one"
    assert spec["prNumber"] == 9
    for key in (
        "continueFrom",
        "releaseVersion",
        "targetEnvironment",
        "requireApproval",
        "approvedBy",
        "interceptBackend",
    ):
        assert key not in spec
    assert sr["metadata"]["name"].startswith("stackrun-pr-")


def test_team_yaml_to_cr():
    cr = team_yaml_to_cr(
        {
            "name": "default",
            "namespace": "tekton-pipelines",
            "imageRegistry": "localhost:5000",
            "stacks": ["stacks/stack-one.yaml"],
        },
        team_dir_name="default",
    )
    assert cr["kind"] == "Team"
    assert cr["spec"]["targetNamespace"] == "tekton-pipelines"
    assert cr["spec"]["stacks"] == ["stacks/stack-one.yaml"]
