import socket
from pathlib import Path

from tekton_dag_common.propagation_validate import evaluate_propagation

ROOT = Path(__file__).resolve().parents[3]


def test_reserve_ports_holds_unique_ports_until_released():
    import runpy

    ns = runpy.run_path(str(ROOT / "scripts" / "local_hop_chain" / "run.py"))
    ports, holders = ns["_reserve_ports"](["demo-fe", "release-lifecycle-demo", "demo-api"])
    try:
        assert set(ports) == {"demo-fe", "release-lifecycle-demo", "demo-api"}
        assert len(set(ports.values())) == 3
        for port in ports.values():
            probe = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
            try:
                try:
                    probe.bind(("127.0.0.1", port))
                except OSError:
                    continue
                raise AssertionError(f"reserved port {port} was reusable while held")
            finally:
                probe.close()
    finally:
        for sock in holders:
            sock.close()


def test_local_hop_chain_script_copies_original_override():
    import runpy

    ns = runpy.run_path(str(ROOT / "scripts" / "local_hop_chain" / "run.py"))
    code = ns["run"]()
    assert code == 0


def test_rewritten_local_report_still_fails_closed():
    report = evaluate_propagation(
        {
            "app": "demo-fe",
            "session": "pr-42",
            "hops": [
                {
                    "app": "release-lifecycle-demo",
                    "session": "minted",
                    "hops": [{"app": "demo-api", "session": "minted"}],
                }
            ],
        },
        chain="demo-fe release-lifecycle-demo demo-api",
        header_value="pr-42",
        build_apps="demo-api",
    )
    assert not report.ok
