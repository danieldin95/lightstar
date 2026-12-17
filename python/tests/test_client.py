"""Unit tests for the LightStar Python client (standard library only).

Run from the repository root:

    PYTHONPATH=python python3 -m unittest discover -s python/tests -v
"""

import json
import os
import sys
import threading
import unittest
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

from lightstar import LightStar, LightStarError, LightStarTimeout  # noqa: E402


class _Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):  # keep unittest output clean
        pass

    def _handle(self, method):
        length = int(self.headers.get("Content-Length") or 0)
        payload = self.rfile.read(length) if length else b""
        self.server.calls.append({
            "method": method,
            "path": self.path,
            "headers": dict(self.headers),
            "body": payload,
        })
        key = (method, urllib.parse.urlsplit(self.path).path)
        queue = self.server.responses.get(key)
        if queue is None:
            self.send_error(404)
            return
        item = queue.pop(0) if isinstance(queue, list) else queue
        if callable(item):
            item = item(self)
        if len(item) == 2:
            item = (item[0], item[1], {})
        status, body, headers = item
        if isinstance(body, str):
            body = body.encode("utf-8")
        elif not isinstance(body, (bytes, bytearray)):
            body = json.dumps(body).encode("utf-8")
        self.send_response(status)
        for name, value in (headers or {}).items():
            self.send_header(name, value)
        if "Content-Type" not in (headers or {}):
            self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        self._handle("GET")

    def do_POST(self):
        self._handle("POST")

    def do_PUT(self):
        self._handle("PUT")

    def do_DELETE(self):
        self._handle("DELETE")


class FakeServer:
    def __init__(self):
        self.httpd = ThreadingHTTPServer(("127.0.0.1", 0), _Handler)
        self.httpd.calls = []
        self.httpd.responses = {}
        self.thread = threading.Thread(target=self.httpd.serve_forever, daemon=True)

    def __enter__(self):
        self.thread.start()
        return self

    def __exit__(self, *exc):
        self.httpd.shutdown()
        self.httpd.server_close()

    @property
    def url(self):
        host, port = self.httpd.server_address
        return "http://%s:%d" % (host, port)

    @property
    def calls(self):
        return self.httpd.calls

    def route(self, method, path, *responses):
        self.httpd.responses[(method, path)] = list(responses) if len(responses) > 1 else responses[0]

    def last(self):
        return self.calls[-1]


class ClientTests(unittest.TestCase):
    def test_token_auth_and_health(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/health", (200, {"status": "ok", "version": "2.1.0"}))
            srv.route("GET", "/api/v1/health", (200, {"status": "ok"}))
            ls = LightStar(srv.url, token="lst_test")
            self.assertEqual(ls.health()["status"], "ok")
            # The public probe must not carry credentials.
            self.assertIsNone(srv.last()["headers"].get("Authorization"))
            ls.v1_health()
            self.assertEqual(srv.last()["headers"].get("Authorization"), "Bearer lst_test")

    def test_basic_auth(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/health", (200, {"status": "ok"}))
            ls = LightStar(srv.url, user="admin", password="secret")
            ls.v1_health()
            header = srv.last()["headers"].get("Authorization")
            self.assertTrue(header.startswith("Basic "))

    def test_error_envelope(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/template/missing",
                      (404, {"error": {"code": "not_found", "message": "template not found"}}))
            ls = LightStar(srv.url, token="lst_test")
            with self.assertRaises(LightStarError) as ctx:
                ls.template("missing")
            self.assertEqual(ctx.exception.status, 404)
            self.assertEqual(ctx.exception.code, "not_found")
            self.assertTrue(ctx.exception.not_found)

    def test_image_register_body(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/image",
                      (201, {"name": "ubuntu", "datastore": "datastore@01", "file": "u.qcow2"}))
            ls = LightStar(srv.url, token="lst_test")
            ls.image_register("ubuntu", "datastore@01", "u.qcow2",
                              os_family="ubuntu", user="ubuntu", arch="arm64")
            body = json.loads(srv.last()["body"])
            self.assertEqual(body["arch"], "arm64")
            self.assertEqual(body["datastore"], "datastore@01")
            self.assertEqual(body["osFamily"], "ubuntu")

    def test_guest_export_image_body(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/instance/golden-vm/export",
                      (201, {"name": "golden", "datastore": "datastore@01",
                             "file": "golden.qcow2", "format": "qcow2"}))
            ls = LightStar(srv.url, token="lst_test")
            image = ls.guest_export_image("golden-vm", name="golden",
                                          datastore="datastore@01",
                                          file="golden.qcow2",
                                          os_family="ubuntu", user="ubuntu",
                                          disk="vda")
            self.assertEqual(image["name"], "golden")
            call = srv.last()
            self.assertEqual(call["method"], "POST")
            body = json.loads(call["body"])
            self.assertEqual(body["name"], "golden")
            self.assertEqual(body["datastore"], "datastore@01")
            self.assertEqual(body["file"], "golden.qcow2")
            self.assertEqual(body["osFamily"], "ubuntu")
            self.assertEqual(body["defaultUser"], "ubuntu")
            self.assertEqual(body["disk"], "vda")

    def test_guest_create_start_and_idempotency(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/instance", (201, {"name": "ci-1", "uuid": "u-1"}))
            ls = LightStar(srv.url, token="lst_test")
            ls.guest_create("ci-1", template="ubuntu", start=True, arch="arm64",
                            ssh_keys=["ssh-ed25519 AAAA"], idempotency_key="k-1")
            call = srv.last()
            body = json.loads(call["body"])
            self.assertEqual(body["start"], "true")
            self.assertEqual(body["template"], "ubuntu")
            self.assertEqual(body["arch"], "arm64")
            self.assertEqual(body["cloudInit"]["sshKeys"], ["ssh-ed25519 AAAA"])
            self.assertEqual(call["headers"].get("Idempotency-Key"), "k-1")

    def test_guest_wait_polls_status(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/instance/ci-1/status",
                      (200, {"state": "running", "ready": False}),
                      (200, {"state": "running", "ready": True, "ip": "192.1.0.10"}))
            ls = LightStar(srv.url, token="lst_test")
            status = ls.guest_wait("ci-1", timeout=5, interval=0.01)
            self.assertEqual(status["ip"], "192.1.0.10")

    def test_guest_wait_timeout(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/instance/ci-1/status",
                      (200, {"state": "running", "ready": False}))
            ls = LightStar(srv.url, token="lst_test")
            with self.assertRaises(LightStarTimeout):
                ls.guest_wait("ci-1", timeout=0.05, interval=0.01)

    def test_portmap_bind(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/instance/ci-1/portmap",
                      (201, {"id": "pm-1", "hostPort": 9000}))
            ls = LightStar(srv.url, token="lst_test")
            mapping = ls.portmap_add("ci-1", 22, bind="0.0.0.0")
            self.assertEqual(mapping["hostPort"], 9000)
            self.assertEqual(json.loads(srv.last()["body"])["bind"], "0.0.0.0")

    def test_secret_public_key_is_text(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/secret/ci-key/public-key",
                      (200, "ssh-ed25519 AAAA ci\n", {"Content-Type": "text/plain"}))
            ls = LightStar(srv.url, token="lst_test")
            self.assertTrue(ls.secret_public_key("ci-key").startswith("ssh-ed25519 "))

    def test_environment_separate_auto_repo(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/environment", (201, {"environment": {"name": "app"}}))
            srv.route("POST", "/api/v1/environment/preflight", (200, {"ok": True}))
            ls = LightStar(srv.url, token="lst_test")
            ls.environment_create(
                "app", "git@github.com:acme/app.git", template="ubuntu",
                ref="main", secret="project-key",
                auto_url="git@github.com:acme/star-auto.git", auto_ref="auto-main",
                auto_path="/home/ubuntu/star-auto", auto_dir=".star/auto",
                auto_secret="auto-key")
            body = json.loads(srv.last()["body"])
            project = body["project"]
            self.assertEqual(project["url"], "git@github.com:acme/app.git")
            self.assertEqual(project["auth"]["secretRef"], "project-key")
            self.assertEqual(project["auto"], {
                "url": "git@github.com:acme/star-auto.git", "ref": "auto-main",
                "path": "/home/ubuntu/star-auto", "dir": ".star/auto",
                "auth": {"type": "ssh_deploy_key", "secretRef": "auto-key"},
            })
            ls.environment_preflight(
                "git@github.com:acme/app.git", ref="main", secret_ref="project-key",
                auto_url="git@github.com:acme/star-auto.git", auto_ref="auto-main",
                auto_secret_ref="auto-key")
            body = json.loads(srv.last()["body"])
            self.assertEqual(body["auto"], {
                "url": "git@github.com:acme/star-auto.git", "ref": "auto-main",
                "secretRef": "auto-key",
            })

    def test_environment_log_shape(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/environment/app/log",
                      (200, {"name": "app",
                             "bootstrap": {"stage": "clone", "state": "done"},
                             "log": "== lightstar-bootstrap start"}))
            ls = LightStar(srv.url, token="lst_test")
            log = ls.environment_log("app")
            self.assertEqual(log["bootstrap"]["state"], "done")

    def test_token_self(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/token/self",
                      (200, {"name": "ci", "scopes": ["instance:rw"], "user": "admin"}))
            ls = LightStar(srv.url, token="lst_test")
            self.assertEqual(ls.token_self()["name"], "ci")

    def test_events_stream(self):
        body = (b"event: instance.ready\n"
                b"data: {\"type\":\"instance.ready\",\"name\":\"ci-1\"}\n\n")
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/events",
                      (200, body, {"Content-Type": "text/event-stream"}))
            ls = LightStar(srv.url, token="lst_test")
            events = []
            for event in ls.events():
                events.append(event)
                break
            self.assertEqual(events[0]["name"], "ci-1")

    def test_guest_create_user_data(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/instance", (201, {"name": "ci-1"}))
            ls = LightStar(srv.url, token="lst_test")
            ls.guest_create("ci-1", template="ubuntu",
                            user_data="#cloud-config\nruncmd: [echo ok]")
            body = json.loads(srv.last()["body"])
            self.assertEqual(body["cloudInit"]["userData"], "#cloud-config\nruncmd: [echo ok]")

    def test_guest_by_id(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/instance/u-1", (200, {"name": "ci-1", "uuid": "u-1"}))
            ls = LightStar(srv.url, token="lst_test")
            self.assertEqual(ls.guest_by_id("u-1")["uuid"], "u-1")

    def test_audit_query(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/audit",
                      (200, {"items": [{"user": "token:ci"}], "metadata": {"total": 1}}))
            ls = LightStar(srv.url, token="lst_test")
            result = ls.audit(q="ci", limit=2)
            self.assertEqual(result["metadata"]["total"], 1)
            params = urllib.parse.parse_qs(urllib.parse.urlsplit(srv.last()["path"]).query)
            self.assertEqual(params["q"], ["ci"])
            self.assertEqual(params["limit"], ["2"])

    def test_environment_log_follow(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/environment/app/log",
                      (200, {"bootstrap": {"stage": "clone", "state": "running"}}),
                      (200, {"bootstrap": {"stage": "clone", "state": "done"}}))
            ls = LightStar(srv.url, token="lst_test")
            log = ls.environment_log_follow("app", timeout=5, interval=0.01)
            self.assertEqual(log["bootstrap"]["state"], "done")

    def test_environment_log_follow_timeout(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/environment/app/log",
                      (200, {"bootstrap": {"stage": "clone", "state": "running"}}))
            ls = LightStar(srv.url, token="lst_test")
            with self.assertRaises(LightStarTimeout):
                ls.environment_log_follow("app", timeout=0.05, interval=0.01)

    def test_cluster_environment_guest(self):
        with FakeServer() as srv:
            envs = "/api/v1/cluster/environments"
            inst = "/api/v1/cluster/instances/uuid-a"
            member = {"node": "a&b", "instance": "uuid-a"}
            srv.route("POST", envs, (202, {"taskId": "ct-1"}))
            srv.route("GET", envs + "/lab", (200, {"members": [member]}))
            srv.route("GET", inst, (200, {"uuid": "uuid-a"}))
            srv.route("POST", inst + "/action", (200, {}))
            srv.route("DELETE", inst, (200, {}))
            ls = LightStar(srv.url, token="lst_test")
            spec = {"name": "lab", "template": "ubuntu"}
            self.assertEqual(ls.cluster_environment_create(spec)["taskId"], "ct-1")
            self.assertEqual(json.loads(srv.last()["body"]), spec)
            guest = ls.cluster_environment("lab")["members"][0]
            args = (guest["instance"], guest["node"])
            self.assertEqual(ls.cluster_guest(*args)["uuid"], "uuid-a")
            self.assertEqual(srv.last()["path"], inst + "?node=a%26b")
            ls.cluster_guest_action(*args, action="shutdown")
            self.assertEqual(json.loads(srv.last()["body"]), {"node": "a&b", "action": "shutdown"})
            ls.cluster_guest_delete(*args)
            self.assertEqual(srv.last()["path"], inst + "?node=a%26b")
            self.assertEqual(srv.last()["method"], "DELETE")

    def test_cluster_environment_log(self):
        with FakeServer() as srv:
            path = "/api/v1/cluster/environments/app/log"
            srv.route("GET", path, (200, {"bootstrap": {"state": "pending"}}),
                      (200, {"bootstrap": {"state": "running"}}),
                      (200, {"bootstrap": {"state": "failed", "exitCode": 128},
                             "log": "clone failed"}),
                      (404, {"error": {"code": "not_found"}}))
            ls = LightStar(srv.url, token="lst_test")
            self.assertEqual(ls.cluster_environment_log("app")["bootstrap"]["state"], "pending")
            self.assertEqual(srv.last()["path"], path)
            result = ls.cluster_environment_log_follow("app", member="a&node=b", interval=0.01)
            self.assertEqual(result["log"], "clone failed")
            self.assertEqual(result["bootstrap"]["exitCode"], 128)
            for call in srv.calls[1:]:
                self.assertEqual(call["path"], path + "?member=a%26node%3Db")
            with self.assertRaises(LightStarError) as err:
                ls.cluster_environment_log_follow("app")
            self.assertTrue(err.exception.not_found)
            self.assertEqual(len(srv.calls), 4)

    def test_image_preflight(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/image/preflight",
                      (200, {"reachable": True, "status": 200, "contentLength": 10}))
            ls = LightStar(srv.url, token="lst_test")
            probe = ls.image_preflight("https://mirror.example/base.qcow2")
            self.assertTrue(probe["reachable"])
            self.assertEqual(json.loads(srv.last()["body"])["url"],
                             "https://mirror.example/base.qcow2")

    def test_image_upload_streams_file(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/image/upload", (201, {"name": "up", "file": "up.raw"}))
            ls = LightStar(srv.url, token="lst_test")
            local = os.path.join(self._tmpdir(), "up.raw")
            with open(local, "wb") as handle:
                handle.write(b"image-bytes")
            image = ls.image_upload("up", local, "ds1", file="up.raw", os_family="linux", arch="aarch64")
            self.assertEqual(image["name"], "up")
            call = srv.last()
            self.assertIn("datastore=ds1", call["path"])
            self.assertIn("arch=aarch64", call["path"])
            self.assertIn(b"filename=\"up.raw\"", call["body"])
            self.assertIn(b"image-bytes", call["body"])
            self.assertIn("multipart/form-data", call["headers"].get("Content-Type", ""))

    def test_image_download_wait(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/image/download",
                      (202, {"taskId": "t1", "name": "dl", "state": "running"}))
            srv.route("GET", "/api/v1/task/t1", (200, {"id": "t1", "state": "done"}))
            srv.route("GET", "/api/v1/image/dl",
                      (200, {"name": "dl", "datastore": "ds1", "file": "dl.raw"}))
            ls = LightStar(srv.url, token="lst_test")
            image = ls.image_download("dl", "https://mirror.example/dl.raw", "ds1",
                                      wait=True, timeout=5, arch="x86_64")
            self.assertEqual(json.loads(srv.calls[0]["body"])["arch"], "x86_64")
            self.assertEqual(image["name"], "dl")

    def test_image_download_failure(self):
        with FakeServer() as srv:
            srv.route("POST", "/api/v1/image/download",
                      (202, {"taskId": "t2", "name": "bad", "state": "running"}))
            srv.route("GET", "/api/v1/task/t2",
                      (200, {"id": "t2", "state": "failed",
                             "errorCode": "checksum_mismatch", "error": "sha256"}))
            ls = LightStar(srv.url, token="lst_test")
            with self.assertRaises(LightStarError) as ctx:
                ls.image_download("bad", "https://mirror.example/bad.raw", "ds1",
                                  wait=True, timeout=5)
            self.assertEqual(ctx.exception.code, "checksum_mismatch")

    def test_image_delete_purge(self):
        with FakeServer() as srv:
            srv.route("DELETE", "/api/v1/image/up", (200, {"message": "deleted"}))
            ls = LightStar(srv.url, token="lst_test")
            ls.image_delete("up", force=True, purge=True)
            params = urllib.parse.parse_qs(urllib.parse.urlsplit(srv.last()["path"]).query)
            self.assertEqual(params["force"], ["true"])
            self.assertEqual(params["purge"], ["true"])

    def test_facts_endpoints(self):
        with FakeServer() as srv:
            srv.route("GET", "/api/v1/instance/ci-1/diagnostics",
                      (200, {"errorClass": "ssh_unreachable", "envSide": True,
                             "suggestedAction": "retry"}))
            srv.route("GET", "/api/v1/instance/ci-1/logs",
                      (200, {"items": [{"name": "console", "sha256": "abc"}]}))
            srv.route("GET", "/api/v1/instance/ci-1/logs/console",
                      (200, "boot login:", {"Content-Type": "text/plain"}))
            srv.route("GET", "/api/v1/instance/ci-1/diff",
                      (200, {"equal": True, "changes": []}))
            srv.route("POST", "/api/v1/instance/ci-1/bundle",
                      (201, {"id": "bnd-1", "entries": []}))
            srv.route("GET", "/api/v1/bundle/bnd-1",
                      (200, {"id": "bnd-1", "entries": []}))
            srv.route("GET", "/api/v1/bundle/bnd-1/entries/vm.xml",
                      (200, "<domain/>", {"Content-Type": "application/xml"}))
            srv.route("GET", "/api/v1/environment/app/diagnostics",
                      (200, {"errorClass": "none", "envSide": False}))
            srv.route("POST", "/api/v1/environment/app/bundle",
                      (201, {"id": "bnd-2", "environment": "app"}))
            ls = LightStar(srv.url, token="lst_test")

            report = ls.guest_diagnostics("ci-1")
            self.assertTrue(report["envSide"])
            self.assertEqual(report["suggestedAction"], "retry")

            logs = ls.guest_logs("ci-1")
            self.assertEqual(logs["items"][0]["sha256"], "abc")
            self.assertEqual(ls.guest_log("ci-1"), "boot login:")
            ls.guest_log("ci-1", limit=4096)
            self.assertIn("bytes=4096", srv.last()["path"])

            self.assertTrue(ls.guest_diff("ci-1")["equal"])
            self.assertEqual(ls.guest_bundle_create("ci-1", reason="test")["id"], "bnd-1")
            self.assertIn("reason=test", srv.calls[-1]["path"])
            self.assertEqual(ls.bundle("bnd-1")["id"], "bnd-1")
            self.assertIn("<domain", ls.bundle_entry("bnd-1", "vm.xml"))
            self.assertFalse(ls.environment_diagnostics("app")["envSide"])
            self.assertEqual(ls.environment_bundle_create("app")["id"], "bnd-2")

    def _tmpdir(self):
        import tempfile
        return tempfile.mkdtemp(prefix="lightstar-sdk-")


if __name__ == "__main__":
    unittest.main()
