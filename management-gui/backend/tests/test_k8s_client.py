"""Tests for k8s_client.py — mocks the Kubernetes Python client."""

from unittest.mock import patch, MagicMock

import k8s_client


@patch("k8s_client.get_api")
def test_list_pipelineruns(mock_get_api):
    mock_api = MagicMock()
    mock_api.list_namespaced_custom_object.return_value = {
        "items": [
            {"metadata": {"name": "run-1"}},
            {"metadata": {"name": "run-2"}},
        ]
    }
    mock_get_api.return_value = mock_api

    result = k8s_client.list_pipelineruns("ctx", "ns")
    assert len(result) == 2
    assert result[0]["metadata"]["name"] == "run-1"
    mock_api.list_namespaced_custom_object.assert_called_once_with(
        group="tekton.dev", version="v1", namespace="ns",
        plural="pipelineruns", limit=50, label_selector="",
    )


@patch("k8s_client.get_api")
def test_list_pipelineruns_api_error(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.list_namespaced_custom_object.side_effect = ApiException(status=500, reason="Internal")
    mock_get_api.return_value = mock_api

    result = k8s_client.list_pipelineruns("ctx", "ns")
    assert result == []


@patch("k8s_client.get_api")
def test_get_pipelinerun(mock_get_api):
    mock_api = MagicMock()
    mock_api.get_namespaced_custom_object.return_value = {
        "metadata": {"name": "run-abc"},
        "status": {"conditions": [{"reason": "Succeeded"}]},
    }
    mock_get_api.return_value = mock_api

    result = k8s_client.get_pipelinerun("ctx", "ns", "run-abc")
    assert result["metadata"]["name"] == "run-abc"


@patch("k8s_client.get_api")
def test_get_pipelinerun_not_found(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.get_namespaced_custom_object.side_effect = ApiException(status=404, reason="Not Found")
    mock_get_api.return_value = mock_api

    result = k8s_client.get_pipelinerun("ctx", "ns", "no-such-run")
    assert result is None


@patch("k8s_client.get_api")
def test_list_taskruns_with_filter(mock_get_api):
    mock_api = MagicMock()
    mock_api.list_namespaced_custom_object.return_value = {"items": [{"metadata": {"name": "tr-1"}}]}
    mock_get_api.return_value = mock_api

    result = k8s_client.list_taskruns("ctx", "ns", pipelinerun_name="run-abc")
    assert len(result) == 1
    mock_api.list_namespaced_custom_object.assert_called_once_with(
        group="tekton.dev", version="v1", namespace="ns",
        plural="taskruns", label_selector="tekton.dev/pipelineRun=run-abc",
    )


@patch("k8s_client.get_api")
def test_list_stackruns(mock_get_api):
    mock_api = MagicMock()
    mock_api.list_namespaced_custom_object.return_value = {
        "items": [{"metadata": {"name": "sr-1"}}]
    }
    mock_get_api.return_value = mock_api
    result = k8s_client.list_stackruns("ctx", "ns")
    assert result[0]["metadata"]["name"] == "sr-1"
    mock_api.list_namespaced_custom_object.assert_called_once_with(
        group="tektondag.io", version="v1alpha1", namespace="ns",
        plural="stackruns", limit=50, label_selector="",
    )


@patch("k8s_client.get_api")
def test_get_stackrun_not_found(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.get_namespaced_custom_object.side_effect = ApiException(status=404, reason="Not Found")
    mock_get_api.return_value = mock_api
    assert k8s_client.get_stackrun("ctx", "ns", "missing") is None


@patch("k8s_client.get_api")
def test_patch_stackrun(mock_get_api):
    mock_api = MagicMock()
    mock_api.patch_namespaced_custom_object.return_value = {
        "metadata": {"name": "sr-1"},
        "spec": {"approvedBy": "alice"},
    }
    mock_get_api.return_value = mock_api
    result = k8s_client.patch_stackrun("ctx", "ns", "sr-1", {"spec": {"approvedBy": "alice"}})
    assert result["spec"]["approvedBy"] == "alice"


@patch("k8s_client.get_api")
def test_create_stackrun_returns_name(mock_get_api):
    mock_api = MagicMock()
    mock_api.create_namespaced_custom_object.return_value = {
        "metadata": {"name": "stackrun-pr-abc"}
    }
    mock_get_api.return_value = mock_api
    manifest = {"kind": "StackRun", "metadata": {"name": "stackrun-pr-abc"}}
    assert k8s_client.create_stackrun("ctx", "ns", manifest) == "stackrun-pr-abc"
    mock_api.create_namespaced_custom_object.assert_called_once_with(
        group="tektondag.io", version="v1alpha1", namespace="ns",
        plural="stackruns", body=manifest,
    )


@patch("k8s_client.get_api")
def test_create_stackrun_api_error_raises(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.create_namespaced_custom_object.side_effect = ApiException(
        status=409, reason="Conflict"
    )
    mock_get_api.return_value = mock_api
    try:
        k8s_client.create_stackrun("ctx", "ns", {"kind": "StackRun"})
    except ApiException as exc:
        assert exc.status == 409
    else:
        raise AssertionError("create_stackrun must raise on API errors")


@patch("k8s_client.get_api")
def test_get_stackrun_returns_body_and_other_errors_raise(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.get_namespaced_custom_object.return_value = {"metadata": {"name": "sr-1"}}
    mock_get_api.return_value = mock_api
    assert k8s_client.get_stackrun("ctx", "ns", "sr-1")["metadata"]["name"] == "sr-1"

    mock_api.get_namespaced_custom_object.side_effect = ApiException(
        status=500, reason="Internal"
    )
    try:
        k8s_client.get_stackrun("ctx", "ns", "sr-1")
    except ApiException as exc:
        assert exc.status == 500
    else:
        raise AssertionError("non-404 get_stackrun errors must raise")


@patch("k8s_client.get_api")
def test_get_pipelinerun_other_status_raises(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.get_namespaced_custom_object.side_effect = ApiException(
        status=403, reason="Forbidden"
    )
    mock_get_api.return_value = mock_api
    try:
        k8s_client.get_pipelinerun("ctx", "ns", "run-1")
    except ApiException as exc:
        assert exc.status == 403
    else:
        raise AssertionError("non-404 get_pipelinerun errors must raise")


@patch("k8s_client.get_api")
def test_list_stackruns_and_taskruns_api_error_returns_empty(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.list_namespaced_custom_object.side_effect = ApiException(
        status=500, reason="Internal"
    )
    mock_get_api.return_value = mock_api
    assert k8s_client.list_stackruns("ctx", "ns") == []
    assert k8s_client.list_taskruns("ctx", "ns") == []


@patch("k8s_client.get_api")
def test_list_teams_api_error_returns_empty(mock_get_api):
    from kubernetes.client.rest import ApiException
    mock_api = MagicMock()
    mock_api.list_namespaced_custom_object.side_effect = ApiException(
        status=404, reason="Not Found"
    )
    mock_get_api.return_value = mock_api
    assert k8s_client.list_teams("ctx", "ns") == []


@patch("k8s_client.get_core_api")
def test_list_secret_and_configmap_names(mock_get_core):
    secret = MagicMock()
    secret.metadata.name = "demo-fe-db"
    cm = MagicMock()
    cm.metadata.name = "demo-fe-config"
    api = MagicMock()
    api.list_namespaced_secret.return_value = MagicMock(items=[secret])
    api.list_namespaced_config_map.return_value = MagicMock(items=[cm])
    mock_get_core.return_value = api
    assert k8s_client.list_secret_names("ctx", "staging") == {"demo-fe-db"}
    assert k8s_client.list_configmap_names("ctx", "staging") == {"demo-fe-config"}
    api.list_namespaced_secret.assert_called_once_with(namespace="staging")
    api.list_namespaced_config_map.assert_called_once_with(namespace="staging")


def test_get_api_caches_client():
    k8s_client._clients.clear()
    with patch("k8s_client.config") as mock_config, \
         patch("k8s_client.client") as mock_client:
        mock_config.new_client_from_config.return_value = MagicMock()
        mock_client.CustomObjectsApi.return_value = MagicMock()

        api1 = k8s_client.get_api("test-ctx")
        api2 = k8s_client.get_api("test-ctx")
        assert api1 is api2
        mock_config.new_client_from_config.assert_called_once_with(context="test-ctx")

    k8s_client._clients.clear()
