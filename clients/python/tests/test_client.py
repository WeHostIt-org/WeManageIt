import json
import os
import sys
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))

from wemanageit import ApiError, Client, Timeout  # noqa: E402

seen = []


class Handler(BaseHTTPRequestHandler):
    polls = 0

    def log_message(self, *args):
        pass

    def reply(self, code, body):
        raw = json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def do_GET(self):
        seen.append(("GET", self.path, self.headers.get("Authorization"), self.headers.get("X-WMI-Request")))
        if self.path.startswith("/api/environments"):
            self.reply(200, [{"id": "e1", "name": "web"}])
        elif self.path == "/api/jobs/j1":
            Handler.polls += 1
            self.reply(200, {"id": "j1", "state": "succeeded" if Handler.polls > 2 else "running"})
        elif self.path == "/api/jobs/stuck":
            self.reply(200, {"id": "stuck", "state": "running"})
        else:
            self.reply(404, {"error": "Not found"})

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = json.loads(self.rfile.read(length)) if length else None
        seen.append(("POST", self.path, self.headers.get("Authorization"), self.headers.get("X-WMI-Request"), body))
        if self.path == "/api/actions/a%2Fb/run":
            self.reply(202, {"id": "j1", "state": "pending"})
        else:
            self.reply(409, {"error": "This Action changed since you opened it."})


class ClientTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = HTTPServer(("127.0.0.1", 0), Handler)
        threading.Thread(target=cls.server.serve_forever, daemon=True).start()
        cls.wmi = Client("http://127.0.0.1:%d/" % cls.server.server_port, "wmi_test")

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()

    def test_reads_with_query_and_key(self):
        self.assertEqual(self.wmi.list_environments({"tag": "prod", "all": True})[0]["name"], "web")
        method, path, auth, header = seen[-1]
        self.assertEqual((method, path, auth, header), ("GET", "/api/environments?tag=prod&all=true", "Bearer wmi_test", None))

    def test_run_and_wait(self):
        job = self.wmi.run_action("a/b", {"version": 2, "arguments": {"x": 1}})
        self.assertEqual(seen[-1][1:], ("/api/actions/a%2Fb/run", "Bearer wmi_test", "1", {"version": 2, "arguments": {"x": 1}}))
        done = self.wmi.wait_for_job(job["id"], interval=0.01)
        self.assertEqual(done["state"], "succeeded")
        with self.assertRaises(Timeout):
            self.wmi.wait_for_job("stuck", timeout=0.05, interval=0.01)

    def test_errors(self):
        with self.assertRaises(ApiError) as e:
            self.wmi.run_flow("f1", {"version": 1})
        self.assertEqual(e.exception.status, 409)
        self.assertIn("changed", e.exception.message)
        with self.assertRaises(ApiError) as e:
            self.wmi.call("GET", "/api/missing")
        self.assertEqual(e.exception.status, 404)

    def test_every_operation_is_a_method(self):
        for name in ("list_event_triggers", "request_promotion", "list_item_versions", "model_context_protocol", "list_worker_groups"):
            self.assertTrue(callable(getattr(self.wmi, name)), name)


if __name__ == "__main__":
    unittest.main()
