"""Reads the igloo's agent on its local socket (spec §12.20)."""

import http.client
import json
import os
import socket

# The agent's socket (Go: agentapi.SocketPath). IGLU_AGENT_SOCKET moves it, for tests.
SOCKET = os.environ.get("IGLU_AGENT_SOCKET", "/run/iglu/agent.sock")


class _UnixConnection(http.client.HTTPConnection):
    def __init__(self, path: str, timeout: float = 5):
        super().__init__("iglu", timeout=timeout)
        self._path = path

    def connect(self):
        self.sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.sock.settimeout(self.timeout)
        self.sock.connect(self._path)


def call(method: str, path: str, sock: str | None = None, body: dict | None = None, timeout: float = 5) -> tuple[int, bytes]:
    """One request to the agent; raises OSError when it is not there."""
    conn = _UnixConnection(sock or SOCKET, timeout)
    try:
        if body is None:
            conn.request(method, path)
        else:
            conn.request(method, path, json.dumps(body), {"Content-Type": "application/json"})
        res = conn.getresponse()
        return res.status, res.read(1 << 20)
    finally:
        conn.close()


def igloo(sock: str | None = None) -> dict | None:
    """The igloo as the agent knows it, or None until Iglu has told it."""
    status, body = call("GET", "/v1/igloo", sock)
    if status == 503:
        return None
    if status != 200:
        raise OSError(f"the agent answered {status}")
    return json.loads(body)


def keep_working(sock: str | None = None) -> None:
    """Counts as use of the igloo, so its idle stop moves."""
    status, _ = call("POST", "/v1/keep-working", sock)
    if status != 204:
        raise OSError(f"the agent answered {status}")


def data_test(source: str, sock: str | None = None) -> dict:
    """Has the agent try an attached source as the person would use it (spec §8.4)."""
    status, body = call("POST", "/v1/data-test", sock, {"source": source}, timeout=90)
    if status != 200:
        raise OSError(f"the agent answered {status}")
    return json.loads(body)


def tutorial_step(step: str, sock: str | None = None) -> None:
    """Tells Iglu a step of the notebooks in ~/tutorials is done (spec §29.3)."""
    status, body = call("POST", "/v1/tutorial-event", sock, {"walkthrough": "jupyter-start", "step": step})
    if status != 204:
        try:
            message = json.loads(body)["message"]
        except (ValueError, KeyError, TypeError):
            message = f"the agent answered {status}"
        raise OSError(message)
