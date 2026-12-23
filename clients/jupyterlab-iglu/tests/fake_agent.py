"""A stand-in for the agent's socket, for tests and the screenshot run."""

import json
import socketserver
import sys
import threading
from datetime import datetime, timedelta, timezone
from http.server import BaseHTTPRequestHandler

INFO = {
    "igloo_id": "ig-1", "name": "risk-model", "template": "python-data", "template_version": "2026.12.1",
    "template_update": "2026.12.2", "apps": ["jupyterlab", "vscode"], "cores": 2, "memory_mb": 4096, "disk_gb": 20,
    "links": {"igloo": "https://iglu.example/igloos/ig-1?source=editor", "finish": "https://iglu.example/igloos/ig-1?action=finish&source=editor",
              "settings": "https://iglu.example/igloos/ig-1?action=settings&source=editor",
              "save_points": "https://iglu.example/igloos/ig-1?action=save-points&source=editor",
              "help": "https://iglu.example/?help=1&source=editor",
              "report": "https://iglu.example/igloos/ig-1?action=report-problem&source=editor",
              "host_port": "https://iglu.example/igloos/ig-1?action=host-port&source=editor",
              "rename_site": "https://iglu.example/igloos/ig-1?action=rename-site&source=editor"},
    "discoverable": [],
    "sources": [{"slug": "demo-market-data", "name": "demo-market-data", "kind": "postgres", "environment": "dev", "mode": "read", "status": "ok",
                 "env_vars": ["DEMO_MARKET_DATA_URL"], "snippets": {"r": "con <- DBI::dbConnect(odbc::odbc(), .connection_string = Sys.getenv('IGLU_DATA_DEMO_MARKET_DATA_DSN'))",
                                                       "python": "import iglu_data\ndf = iglu_data.read('demo-market-data', 'select * from prices limit 10')\ndf"}}],
    "ports": [{"port": 8501, "process": "streamlit"}], "sites": [], "jobs": [], "tutorials": [],
}


class Agent(socketserver.ThreadingMixIn, socketserver.UnixStreamServer):
    daemon_threads = True
    ready = True
    kept = 0
    idle_in = timedelta(minutes=25)


class Handler(BaseHTTPRequestHandler):
    def address_string(self):
        return "socket"

    def log_message(self, *args):
        pass

    def do_GET(self):
        if self.path != "/v1/igloo":
            return self.send_error(404)
        if not self.server.ready:
            self.send_response(503)
            self.end_headers()
            return
        info = dict(INFO, idle_stop_at=(datetime.now(timezone.utc) + self.server.idle_in).strftime("%Y-%m-%dT%H:%M:%SZ"))
        body = json.dumps(info).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        if self.path == "/v1/tutorial-event":
            event = json.loads(self.rfile.read(int(self.headers.get("Content-Length", "0"))))
            self.server.steps.append(event)
            if event.get("step") == "nope":
                body = b'{"error":"invalid","message":"No such step."}'
                self.send_response(400)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return
            self.send_response(204)
            self.end_headers()
            return
        if self.path == "/v1/data-test":
            self.rfile.read(int(self.headers.get("Content-Length", "0")))
            body = b'{"ok": true, "check": "SELECT 1", "detail": "", "latency_ms": 12}'
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        if self.path != "/v1/keep-working":
            return self.send_error(404)
        self.server.kept += 1
        self.send_response(204)
        self.end_headers()


def start(path: str) -> Agent:
    agent = Agent(path, Handler)
    agent.steps = []
    threading.Thread(target=agent.serve_forever, daemon=True).start()
    return agent


if __name__ == "__main__":  # python fake_agent.py <socket> [idle minutes]
    a = start(sys.argv[1])
    if len(sys.argv) > 2:
        a.idle_in = timedelta(minutes=float(sys.argv[2]))
    threading.Event().wait()
