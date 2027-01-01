"""Neo4j graph_client tests with a fake driver/session (no live Neo4j)."""

from unittest.mock import MagicMock

import pytest

import graph_client


class FakeResult:
    def __init__(self, rows):
        self._rows = list(rows)

    def single(self):
        return self._rows[0] if self._rows else None

    def __iter__(self):
        return iter(self._rows)


class FakeSession:
    def __init__(self, handler):
        self.handler = handler
        self.calls = []

    def run(self, query, **kwargs):
        self.calls.append((query, kwargs))
        return self.handler(query, kwargs)

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False


class FakeDriver:
    def __init__(self, session):
        self._session = session
        self.closed = False

    def session(self):
        return self._session

    def close(self):
        self.closed = True


@pytest.fixture(autouse=True)
def reset_graph_driver():
    graph_client._driver = None
    yield
    graph_client._driver = None


def _install(handler):
    session = FakeSession(handler)
    driver = FakeDriver(session)
    graph_client._driver = driver
    return session, driver


def test_query_test_plan_unknown_service_is_unmapped():
    def handler(query, kwargs):
        assert "MATCH (s:Service {name: $name})" in query
        assert kwargs["name"] == "missing-app"
        return FakeResult([])

    _install(handler)
    plan = graph_client.query_test_plan("missing-app")
    assert plan["tests"] == []
    assert plan["unmapped_area"] == "missing-app"
    assert "needs tests" in plan["message"]


def test_query_test_plan_radius_one_orders_e2e_first():
    def handler(query, kwargs):
        if "RETURN s" in query and "TOUCHES" not in query:
            return FakeResult([{"s": "demo-fe"}])
        if "WHERE t.id IN $ids" in query:
            assert kwargs["ids"] == ["e2e-checkout", "api-health"]
            return FakeResult([{"name": "demo-api"}, {"name": "demo-fe"}])
        if "TOUCHES" in query and "apoc.path" not in query:
            assert kwargs["app"] == "demo-fe"
            return FakeResult(
                [
                    {"id": "e2e-checkout", "type": "e2e"},
                    {"id": "api-health", "type": "individual"},
                ]
            )
        raise AssertionError(query)

    _install(handler)
    plan = graph_client.query_test_plan("demo-fe", radius=1)
    assert [t["id"] for t in plan["tests"]] == ["e2e-checkout", "api-health"]
    assert plan["services"] == ["demo-api", "demo-fe"]
    assert plan["unmapped_area"] == ""
    assert plan["message"] == "2 tests selected (1 e2e, 1 individual)"


def test_query_test_plan_radius_two_uses_calls_subgraph():
    seen = []

    def handler(query, kwargs):
        seen.append(query)
        if "RETURN s" in query and "TOUCHES" not in query:
            return FakeResult([{"s": "demo-fe"}])
        if "apoc.path.subgraphNodes" in query:
            assert kwargs["app"] == "demo-fe"
            assert kwargs["radius"] == 2
            return FakeResult([{"id": "e2e-checkout", "type": "e2e"}])
        if "WHERE t.id IN $ids" in query:
            return FakeResult([{"name": "demo-fe"}])
        raise AssertionError(query)

    _install(handler)
    plan = graph_client.query_test_plan("demo-fe", radius=2)
    assert plan["tests"] == [{"id": "e2e-checkout", "type": "e2e"}]
    assert any("apoc.path.subgraphNodes" in q for q in seen)
    assert not any(
        "MATCH (t:Test)-[:TOUCHES]->(s:Service {name: $app})" in q for q in seen
    )


def test_query_test_plan_mapped_service_without_tests_is_unmapped():
    def handler(query, kwargs):
        if "RETURN s" in query and "TOUCHES" not in query:
            return FakeResult([{"s": "orphan"}])
        return FakeResult([])

    _install(handler)
    plan = graph_client.query_test_plan("orphan")
    assert plan["tests"] == []
    assert plan["unmapped_area"] == "orphan"


def test_ingest_traces_creates_touches_and_calls_between_services():
    session, _ = _install(lambda query, kwargs: FakeResult([]))
    graph_client.ingest_traces(
        [
            {
                "test_id": "e2e-checkout",
                "test_type": "e2e",
                "spans": [
                    {"service": "demo-fe"},
                    {"service": "demo-fe", "resource": "same-hop"},
                    {"service": "demo-api"},
                ],
            }
        ]
    )
    queries = [q for q, _ in session.calls]
    kwargs = [kw for _, kw in session.calls]
    assert any("MERGE (t:Test {id: $id})" in q for q in queries)
    assert kwargs[0]["id"] == "e2e-checkout"
    assert kwargs[0]["type"] == "e2e"
    touches = [kw for q, kw in session.calls if "TOUCHES" in q]
    assert [t["svc"] for t in touches] == ["demo-fe", "demo-fe", "demo-api"]
    calls = [kw for q, kw in session.calls if "CALLS" in q]
    assert calls == [{"from": "demo-fe", "to": "demo-api"}]


def test_ingest_from_file_clears_then_loads(tmp_path):
    fixture = tmp_path / "traces.json"
    fixture.write_text(
        '{"traces":[{"test_id":"t1","spans":[{"service":"demo-api"}]}]}'
    )
    session, _ = _install(lambda query, kwargs: FakeResult([]))
    assert graph_client.ingest_from_file(str(fixture)) == 1
    queries = [q for q, _ in session.calls]
    assert queries[0] == "MATCH (n) DETACH DELETE n"
    assert any("CREATE CONSTRAINT" in q for q in queries)
    assert any("MERGE (t:Test {id: $id})" in q for q in queries)


def test_graph_stats_and_close():
    counts = {
        "MATCH (s:Service) RETURN count(s) AS c": 3,
        "MATCH (t:Test) RETURN count(t) AS c": 4,
        "MATCH ()-[r:TOUCHES]->() RETURN count(r) AS c": 5,
        "MATCH ()-[r:CALLS]->() RETURN count(r) AS c": 2,
    }

    def handler(query, kwargs):
        return FakeResult([{"c": counts[query]}])

    _, driver = _install(handler)
    assert graph_client.graph_stats() == {
        "services": 3,
        "tests": 4,
        "touches_edges": 5,
        "calls_edges": 2,
    }
    graph_client.close()
    assert driver.closed
    assert graph_client._driver is None


def test_get_driver_uses_env_and_caches(monkeypatch):
    created = []

    def fake_driver(uri, auth):
        created.append((uri, auth))
        return MagicMock()

    monkeypatch.setenv("NEO4J_URI", "neo4j://example:7687")
    monkeypatch.setenv("NEO4J_USER", "neo")
    monkeypatch.setenv("NEO4J_PASSWORD", "secret")
    monkeypatch.setattr(graph_client.GraphDatabase, "driver", fake_driver)
    first = graph_client._get_driver()
    second = graph_client._get_driver()
    assert first is second
    assert created == [("neo4j://example:7687", ("neo", "secret"))]
