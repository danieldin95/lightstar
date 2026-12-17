"""A small, dependency free client for the LightStar automation API.

The client talks to the ``/api/v1`` surface (and the few legacy ``/api``
endpoints the v1 API reuses for guest lifecycle) with the Python standard
library only, so it can be copied into a CI image without extra packages.

    from lightstar import LightStar

    ls = LightStar("https://127.0.0.1:10010", token="lst_...")
    ls.health()
    ls.guest_create("ci-1", template="ubuntu", start=True,
                    ssh_keys=[open("id_ed25519.pub").read()])
    ls.guest_wait("ci-1", timeout=180)
    print(ls.guest_ssh("ci-1")["command"])

Authentication is either a bearer token (recommended) or HTTP Basic with a
user name and password; the API returns the same JSON envelopes for both.
"""

import base64
import http.client
import json
import os
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request

from .errors import LightStarError, LightStarTimeout

__all__ = ["LightStar", "LightStarError", "LightStarTimeout"]


def _quote(value):
    return urllib.parse.quote(str(value), safe="")


def _truthy(value):
    return value is True or str(value).lower() in ("1", "true", "yes")


class LightStar:
    """Client for one LightStar server.

    :param url: base URL, for example ``https://127.0.0.1:10010``
    :param token: API token plaintext (``lst_...``)
    :param user: login name for HTTP Basic when no token is given
    :param password: login password for HTTP Basic
    :param verify: verify the TLS certificate (default False, matching the
        self-signed certificate a default install uses)
    :param timeout: per-request timeout in seconds
    """

    def __init__(self, url, token=None, user=None, password=None,
                 verify=False, timeout=30):
        self.url = url.rstrip("/")
        self.token = token
        self.user = user
        self.password = password
        self.timeout = timeout
        self._context = (ssl.create_default_context() if verify
                         else ssl._create_unverified_context())

    # ------------------------------------------------------------ transport ---

    def _auth_headers(self):
        if self.token:
            return {"Authorization": "Bearer " + self.token}
        if self.user is not None:
            raw = ("%s:%s" % (self.user, self.password or "")).encode("utf-8")
            return {"Authorization": "Basic " + base64.b64encode(raw).decode("ascii")}
        return {}

    def _error(self, status, payload):
        code, message = "http_error", ""
        try:
            document = json.loads(payload)
            error = document.get("error") or {}
            code = error.get("code") or code
            message = error.get("message") or ""
        except Exception:
            message = payload.decode("utf-8", "replace").strip()[:300]
        return LightStarError(status, code, message)

    def request(self, method, path, body=None, headers=None, auth=True, raw=False):
        """Perform one HTTP request and decode the JSON answer.

        ``raw=True`` returns the payload as text (used for public keys). A
        non-2xx answer raises :class:`LightStarError` carrying the v1 error
        envelope.
        """
        data = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
        request = urllib.request.Request(self.url + path, data=data, method=method.upper())
        request.add_header("Accept", "application/json")
        if data is not None:
            request.add_header("Content-Type", "application/json")
        if auth:
            for key, value in self._auth_headers().items():
                request.add_header(key, value)
        for key, value in (headers or {}).items():
            request.add_header(key, value)
        try:
            with urllib.request.urlopen(request, timeout=self.timeout,
                                         context=self._context) as response:
                payload = response.read()
        except urllib.error.HTTPError as exc:
            with exc:
                raise self._error(exc.code, exc.read()) from None
        except urllib.error.URLError as exc:
            raise LightStarError(0, "connection_error", str(exc.reason)) from None
        if raw:
            return payload.decode("utf-8", "replace")
        if not payload:
            return None
        try:
            return json.loads(payload)
        except ValueError:
            return payload.decode("utf-8", "replace")

    # --------------------------------------------------------------- health ---

    def health(self):
        """Public liveness probe (``GET /api/health``)."""
        return self.request("GET", "/api/health", auth=False)

    def v1_health(self):
        """Authenticated health with libvirt state and token count."""
        return self.request("GET", "/api/v1/health")

    # --------------------------------------------------------------- tokens ---

    def token_create(self, name, scopes=None, expires=None):
        """Create a token; the plaintext is returned exactly once."""
        body = {"name": name}
        if scopes is not None:
            body["scopes"] = list(scopes)
        if expires:
            body["expires"] = expires
        return self.request("POST", "/api/v1/token", body)

    def token_self(self):
        """Describe the calling token (``GET /api/v1/token/self``)."""
        return self.request("GET", "/api/v1/token/self")

    def tokens(self):
        return self.request("GET", "/api/v1/token")

    def token_delete(self, token_id):
        return self.request("DELETE", "/api/v1/token/" + _quote(token_id))

    # --------------------------------------------------------------- images ---

    def images(self):
        return self.request("GET", "/api/v1/image")

    def image(self, name):
        return self.request("GET", "/api/v1/image/" + _quote(name))

    def image_register(self, name, datastore, file, os_family=None, user=None,
                       sha256=None, arch=None):
        """Register an existing datastore file as an image."""
        body = {"name": name, "datastore": datastore, "file": file}
        if arch:
            body["arch"] = arch
        if os_family:
            body["osFamily"] = os_family
        if user:
            body["defaultUser"] = user
        if sha256:
            body["sha256"] = sha256
        return self.request("POST", "/api/v1/image", body)


    def _connection(self, parts):
        if parts.scheme == "https":
            return http.client.HTTPSConnection(parts.hostname, parts.port or 443,
                                               timeout=self.timeout, context=self._context)
        return http.client.HTTPConnection(parts.hostname, parts.port or 80,
                                          timeout=self.timeout)

    def _upload_file(self, path, local):
        """Stream a local file as multipart/form-data and decode the answer."""
        boundary = "----lightstar" + os.urandom(16).hex()
        filename = os.path.basename(local)
        head = (
            "--%s\r\n"
            "Content-Disposition: form-data; name=\"file\"; filename=\"%s\"\r\n"
            "Content-Type: application/octet-stream\r\n\r\n" % (boundary, filename)
        ).encode("utf-8")
        tail = ("\r\n--%s--\r\n" % boundary).encode("utf-8")
        size = os.path.getsize(local)
        parts = urllib.parse.urlsplit(self.url + path)
        target = parts.path + ("?" + parts.query if parts.query else "")
        connection = self._connection(parts)
        try:
            connection.putrequest("POST", target)
            connection.putheader("Accept", "application/json")
            connection.putheader("Content-Type", "multipart/form-data; boundary=" + boundary)
            connection.putheader("Content-Length", str(len(head) + size + len(tail)))
            for key, value in self._auth_headers().items():
                connection.putheader(key, value)
            connection.endheaders()
            connection.send(head)
            with open(local, "rb") as handle:
                while True:
                    chunk = handle.read(1 << 20)
                    if not chunk:
                        break
                    connection.send(chunk)
            connection.send(tail)
            response = connection.getresponse()
            payload = response.read()
        except OSError as exc:
            raise LightStarError(0, "connection_error", str(exc)) from None
        finally:
            connection.close()
        if response.status < 200 or response.status >= 300:
            raise self._error(response.status, payload)
        return json.loads(payload) if payload else None

    def image_delete(self, name, force=False, purge=False):
        path = "/api/v1/image/" + _quote(name)
        query = []
        if force:
            query.append("force=true")
        if purge:
            query.append("purge=true")
        if query:
            path += "?" + "&".join(query)
        return self.request("DELETE", path)

    def image_preflight(self, url):
        """Check a remote image URL without downloading it."""
        return self.request("POST", "/api/v1/image/preflight", {"url": url})

    def image_upload(self, name, path, datastore, file=None, os_family=None,
                     user=None, sha256=None, arch=None):
        """Stream a local file into the datastore and register it as an image."""
        params = {"name": name, "datastore": datastore}
        if arch:
            params["arch"] = arch
        if file:
            params["file"] = file
        if os_family:
            params["osFamily"] = os_family
        if user:
            params["defaultUser"] = user
        if sha256:
            params["sha256"] = sha256
        query = urllib.parse.urlencode(params)
        return self._upload_file("/api/v1/image/upload?" + query, path)

    def image_download(self, name, url, datastore, file=None, sha256=None,
                       os_family=None, user=None, wait=False, timeout=600, arch=None):
        """Download a remote image in the background.

        With ``wait=True`` the call blocks until the task finishes and returns
        the registered image; a failed task raises :class:`LightStarError`.
        """
        body = {"name": name, "url": url, "datastore": datastore}
        if arch:
            body["arch"] = arch
        if file:
            body["file"] = file
        if sha256:
            body["sha256"] = sha256
        if os_family:
            body["osFamily"] = os_family
        if user:
            body["defaultUser"] = user
        started = self.request("POST", "/api/v1/image/download", body)
        if not wait:
            return started
        task = self.wait_task(started["taskId"], timeout=timeout)
        if task.get("state") == "failed":
            raise LightStarError(422, task.get("errorCode") or "task_failed",
                                 task.get("error") or "image download failed")
        return self.image(name)

    # ------------------------------------------------------------ templates ---

    def templates(self):
        return self.request("GET", "/api/v1/template")

    def template(self, name):
        return self.request("GET", "/api/v1/template/" + _quote(name))

    def template_create(self, name, image, network=None, version=None, cpu=None,
                        mem=None, user=None, os_family=None, min_disk=None,
                        protected=False, interfaces=None):
        """Create a guest template on top of a registered image."""
        body = {"name": name, "image": image}
        if network and not interfaces:
            interfaces = [{"source": network, "model": "virtio"}]
        if interfaces:
            body["interfaces"] = interfaces
        if version:
            body["version"] = version
        if cpu is not None:
            body["defaultCpu"] = int(cpu)
        if mem is not None:
            body["defaultMem"] = int(mem)
        if user:
            body["defaultUser"] = user
        if os_family:
            body["osFamily"] = os_family
        if min_disk:
            body["minDisk"] = min_disk
        if protected:
            body["protected"] = True
        return self.request("POST", "/api/v1/template", body)

    def template_delete(self, name, force=False):
        path = "/api/v1/template/" + _quote(name)
        if force:
            path += "?force=true"
        return self.request("DELETE", path)

    # --------------------------------------------------------------- guests ---

    def guests(self, label=None):
        path = "/api/v1/instance"
        if label:
            path += "?label=" + urllib.parse.quote(label)
        return self.request("GET", path)

    def guest(self, name):
        return self.request("GET", "/api/v1/instance/by-name/" + _quote(name))

    def guest_by_id(self, guest_id):
        """Full instance record from the legacy ``/api/instance/{id}`` view."""
        return self.request("GET", "/api/instance/" + _quote(guest_id))

    def guest_status(self, guest):
        return self.request("GET", "/api/v1/instance/%s/status" % _quote(guest))

    def guest_create(self, name, template=None, image=None, clone=None,
                     start=None, labels=None, cloud_init=None, disks=None,
                     cpu=None, mem=None, ssh_keys=None, user=None,
                     hostname=None, user_data=None, seed_iso=None,
                     idempotency_key=None, arch=None):
        """Create a guest from a template (preferred) or an image.

        ``start`` accepts a bool and is sent as the ``"true"``/``"false"``
        string the API expects. ``cloud_init`` may be given directly or
        derived from ``ssh_keys``/``user``/``hostname``.
        """
        body = {"name": name}
        if arch:
            body["arch"] = arch
        if template:
            body["template"] = template
        if image:
            body["image"] = image
        if clone:
            body["clone"] = clone
        if start is not None:
            body["start"] = "true" if _truthy(start) else "false"
        if labels:
            body["labels"] = dict(labels)
        if disks:
            body["disks"] = disks
        if cpu is not None:
            body["maxCpu"] = int(cpu)
        if mem is not None:
            body["maxMem"] = int(mem)
        init = dict(cloud_init or {})
        if ssh_keys:
            init["sshKeys"] = list(ssh_keys)
        if user:
            init["user"] = user
        if hostname:
            init["hostname"] = hostname
        if user_data:
            init["userData"] = user_data
        if seed_iso:
            init["seedIso"] = seed_iso
        if init:
            body["cloudInit"] = init
        headers = {}
        if idempotency_key:
            headers["Idempotency-Key"] = idempotency_key
        return self.request("POST", "/api/v1/instance", body, headers)

    def guest_wait(self, guest, timeout=300, interval=2):
        """Block until the guest is SSH-ready and return its status."""
        deadline = time.monotonic() + timeout
        last = None
        while time.monotonic() < deadline:
            last = self.guest_status(guest)
            if isinstance(last, dict) and _truthy(last.get("ready")):
                return last
            time.sleep(interval)
        raise LightStarTimeout("guest %s did not become SSH-ready" % guest, last)

    def guest_start(self, guest):
        return self.request("PUT", "/api/instance/%s/start" % _quote(guest))

    def guest_stop(self, guest):
        return self.request("PUT", "/api/instance/%s/destroy" % _quote(guest))

    def guest_delete(self, guest, force=True):
        """Remove a guest; ``force`` stops it first (destroy then delete)."""
        if force:
            self.guest_stop(guest)
        return self.request("DELETE", "/api/instance/" + _quote(guest))

    def guest_ssh(self, guest):
        return self.request("GET", "/api/v1/instance/%s/ssh" % _quote(guest))

    def guest_export_image(self, guest, name=None, datastore=None, file=None,
                           os_family=None, user=None, disk=None):
        """Export a shut-off guest's disk as a standalone catalogue image.

        The guest stays untouched; the resulting qcow2 no longer depends on a
        backing image. ``name`` defaults to the guest name on the server.
        """
        body = {}
        if name:
            body["name"] = name
        if datastore:
            body["datastore"] = datastore
        if file:
            body["file"] = file
        if os_family:
            body["osFamily"] = os_family
        if user:
            body["defaultUser"] = user
        if disk:
            body["disk"] = disk
        return self.request("POST", "/api/v1/instance/%s/export" % _quote(guest), body)

    def guest_address_set(self, guest, host, port=22, user=None):
        body = {"host": host, "port": int(port)}
        if user:
            body["user"] = user
        return self.request("PUT", "/api/v1/instance/%s/ssh/address" % _quote(guest), body)

    def guest_address_clear(self, guest):
        return self.request("DELETE", "/api/v1/instance/%s/ssh/address" % _quote(guest))

    def portmaps(self, guest):
        return self.request("GET", "/api/v1/instance/%s/portmap" % _quote(guest))

    def portmap_add(self, guest, guest_port=22, protocol="tcp", bind=None):
        body = {"guestPort": int(guest_port), "protocol": protocol}
        if bind:
            body["bind"] = bind
        return self.request("POST", "/api/v1/instance/%s/portmap" % _quote(guest), body)

    def portmap_remove(self, guest, mapping_id):
        return self.request(
            "DELETE",
            "/api/v1/instance/%s/portmap/%s" % (_quote(guest), _quote(mapping_id)),
        )

    # ------------------------------------------------------- environment facts —

    def guest_diagnostics(self, guest):
        """Environment-side verdict: class, stage, exit code, suggested action."""
        return self.request("GET", "/api/v1/instance/%s/diagnostics" % _quote(guest))

    def guest_logs(self, guest):
        """Index the console/bootstrap logs with their sha256 and sizes."""
        return self.request("GET", "/api/v1/instance/%s/logs" % _quote(guest))

    def guest_log(self, guest, name="console", limit=None):
        """Download one log transcript as text."""
        path = "/api/v1/instance/%s/logs/%s" % (_quote(guest), _quote(name))
        if limit is not None:
            path += "?bytes=%d" % int(limit)
        return self.request("GET", path, raw=True)

    def guest_diff(self, guest):
        """Compare the persistent domain configuration with the live domain."""
        return self.request("GET", "/api/v1/instance/%s/diff" % _quote(guest))

    def guest_bundle_create(self, guest, reason=None):
        """Capture a diagnostic bundle (snapshot + logs + XML + facts)."""
        path = "/api/v1/instance/%s/bundle" % _quote(guest)
        if reason:
            path += "?reason=" + urllib.parse.quote(str(reason))
        return self.request("POST", path, {})

    def guest_forensics(self, guest):
        """Capture the failure forensics bundle (alias of bundle create)."""
        return self.request("POST", "/api/v1/instance/%s/forensics" % _quote(guest), {})

    def guest_bundles(self, guest):
        return self.request("GET", "/api/v1/instance/%s/bundle" % _quote(guest))

    def bundles(self, instance=None, environment=None):
        query = []
        if instance:
            query.append("instance=" + urllib.parse.quote(str(instance)))
        if environment:
            query.append("environment=" + urllib.parse.quote(str(environment)))
        path = "/api/v1/bundle"
        if query:
            path += "?" + "&".join(query)
        return self.request("GET", path)

    def bundle(self, bundle_id):
        return self.request("GET", "/api/v1/bundle/" + _quote(bundle_id))

    def bundle_delete(self, bundle_id):
        return self.request("DELETE", "/api/v1/bundle/" + _quote(bundle_id))

    def bundle_entry(self, bundle_id, name):
        """Download one bundle entry as text."""
        return self.request(
            "GET",
            "/api/v1/bundle/%s/entries/%s" % (_quote(bundle_id), _quote(name)),
            raw=True,
        )

    def environment_diagnostics(self, name):
        return self.request("GET", "/api/v1/environment/%s/diagnostics" % _quote(name))

    def environment_diff(self, name):
        return self.request("GET", "/api/v1/environment/%s/diff" % _quote(name))

    def environment_bundle_create(self, name, reason=None):
        path = "/api/v1/environment/%s/bundle" % _quote(name)
        if reason:
            path += "?reason=" + urllib.parse.quote(str(reason))
        return self.request("POST", path, {})

    def environment_bundles(self, name):
        return self.request("GET", "/api/v1/environment/%s/bundle" % _quote(name))

    # -------------------------------------------------------------- secrets ---

    def secrets(self):
        return self.request("GET", "/api/v1/secret")

    def secret_create(self, name, type="ssh_deploy_key", public_key=None):
        body = {"name": name, "type": type}
        if public_key:
            body["publicKey"] = public_key
        return self.request("POST", "/api/v1/secret", body)

    def secret_public_key(self, name):
        """Download the public half of a deploy key as text."""
        return self.request("GET", "/api/v1/secret/%s/public-key" % _quote(name), raw=True)

    def secret_delete(self, name, force=False):
        path = "/api/v1/secret/" + _quote(name)
        if force:
            path += "?force=true"
        return self.request("DELETE", path)

    # --------------------------------------------------------- environments ---

    def environments(self):
        return self.request("GET", "/api/v1/environment")

    def environment(self, name):
        return self.request("GET", "/api/v1/environment/" + _quote(name))

    def environment_preflight(self, url, ref=None, secret_ref=None,
                              auto_url=None, auto_ref=None, auto_secret_ref=None):
        body = {"url": url}
        if ref:
            body["ref"] = ref
        if secret_ref:
            body["secretRef"] = secret_ref
        if auto_url:
            auto = {"url": auto_url}
            if auto_ref:
                auto["ref"] = auto_ref
            if auto_secret_ref:
                auto["secretRef"] = auto_secret_ref
            body["auto"] = auto
        return self.request("POST", "/api/v1/environment/preflight", body)

    def environment_create(self, name, project_url, template=None, image=None,
                           ref=None, secret=None, ssh_keys=None, path=None,
                           post_create=None, cpu=None, mem=None, clone=None,
                           wait=False, timeout=300, async_=False,
                           auto_url=None, auto_ref=None, auto_path=None,
                           auto_dir=None, auto_secret=None):
        """Create a project environment (guest + clone + optional postCreate).

        With ``wait=True`` the call blocks until the environment guest is
        SSH-ready and returns that SSH bundle. ``async_=True`` asks the server
        for a task id instead (``202`` + ``taskId``).
        """
        body = {"name": name, "project": {"url": project_url}}
        project = body["project"]
        if ref:
            project["ref"] = ref
        if path:
            project["path"] = path
        if post_create:
            project["postCreate"] = post_create
        if secret:
            project["auth"] = {"type": "ssh_deploy_key", "secretRef": secret}
        if auto_url:
            auto = {"url": auto_url}
            if auto_ref:
                auto["ref"] = auto_ref
            if auto_path:
                auto["path"] = auto_path
            if auto_dir:
                auto["dir"] = auto_dir
            if auto_secret:
                auto["auth"] = {"type": "ssh_deploy_key", "secretRef": auto_secret}
            project["auto"] = auto
        if clone:
            body["clone"] = clone
        if template:
            body["template"] = template
        if image:
            body["image"] = image
            resources = {}
            if cpu is not None:
                resources["cpu"] = int(cpu)
            if mem is not None:
                resources["mem"] = int(mem)
            if resources:
                body["resources"] = resources
        if ssh_keys:
            body["sshKeys"] = list(ssh_keys)
        path_query = "?async=true" if async_ else ""
        created = self.request("POST", "/api/v1/environment" + path_query, body)
        if wait and not async_:
            self.environment_wait(name, timeout=timeout)
            return self.environment_ssh(name)
        return created

    def environment_clone(self, source, name, wait=False, timeout=300, async_=False):
        """Copy an existing environment's spec into a new environment.

        The project, template, deploy key, SSH keys and clone mode are carried
        over; the new environment gets its own guest and bootstrap run.
        """
        path = "/api/v1/environment/%s/clone" % _quote(source)
        if async_:
            path += "?async=true"
        created = self.request("POST", path, {"name": name})
        if wait and not async_:
            self.environment_wait(name, timeout=timeout)
            return self.environment_ssh(name)
        return created

    def environment_wait(self, name, timeout=300, interval=3):
        """Block until the environment guest is SSH-ready."""
        deadline = time.monotonic() + timeout
        last = None
        while time.monotonic() < deadline:
            last = self.environment_ssh(name)
            if isinstance(last, dict) and _truthy(last.get("ready")):
                return last
            time.sleep(interval)
        raise LightStarTimeout("environment %s did not become SSH-ready" % name, last)

    def environment_ssh(self, name):
        return self.request("GET", "/api/v1/environment/%s/ssh" % _quote(name))

    def environment_log(self, name):
        return self.request("GET", "/api/v1/environment/%s/log" % _quote(name))

    def environment_log_follow(self, name, timeout=600, interval=3):
        """Poll the bootstrap transcript until it reaches done or failed."""
        return self._follow_log(name, lambda: self.environment_log(name), timeout, interval)

    def _follow_log(self, name, fetch, timeout, interval):
        deadline = time.monotonic() + timeout
        last = None
        while time.monotonic() < deadline:
            last = fetch()
            state = ((last or {}).get("bootstrap") or {}).get("state")
            if state in ("done", "failed"):
                return last
            time.sleep(interval)
        raise LightStarTimeout("environment %s bootstrap did not finish" % name, last)

    def environment_delete(self, name):
        return self.request("DELETE", "/api/v1/environment/" + _quote(name))

    # ------------------------------------------------------------- PolarStar ---

    def cluster_environment_create(self, spec):
        """Submit a PolarStar environment spec and return its task reference."""
        return self.request("POST", "/api/v1/cluster/environments", spec)

    def cluster_environment(self, name):
        """Read the managed deployment state and its member placements."""
        return self.request("GET", "/api/v1/cluster/environments/" + _quote(name))

    def cluster_environment_log(self, name, member=None):
        """Read the bootstrap transcript of one PolarStar environment member."""
        path = "/api/v1/cluster/environments/%s/log" % _quote(name)
        if member is not None:
            path += "?member=" + _quote(member)
        return self.request("GET", path)

    def cluster_environment_log_follow(self, name, member=None, timeout=600, interval=3):
        """Wait for the member's bootstrap, independently of the create task."""
        return self._follow_log(name, lambda: self.cluster_environment_log(name, member),
                                timeout, interval)

    def cluster_guest(self, guest_id, node):
        """Read one member using its recorded UUID and node."""
        path = "/api/v1/cluster/instances/%s?node=%s" % (_quote(guest_id), _quote(node))
        return self.request("GET", path)

    def cluster_guest_action(self, guest_id, node, action):
        """Request a power operation on the named node."""
        path = "/api/v1/cluster/instances/%s/action" % _quote(guest_id)
        return self.request("POST", path, {"node": node, "action": action})

    def cluster_guest_delete(self, guest_id, node):
        """Remove one stopped guest without shutting it down or deleting its peers."""
        path = "/api/v1/cluster/instances/%s?node=%s" % (_quote(guest_id), _quote(node))
        return self.request("DELETE", path)

    # ----------------------------------------------------------------- audit ---

    def audit(self, q=None, limit=None, offset=None):
        """Query the audit rail (``GET /api/audit``)."""
        query = []
        if q:
            query.append("q=" + urllib.parse.quote(str(q)))
        if limit is not None:
            query.append("limit=" + str(int(limit)))
        if offset is not None:
            query.append("offset=" + str(int(offset)))
        path = "/api/audit"
        if query:
            path += "?" + "&".join(query)
        return self.request("GET", path)

    # ---------------------------------------------------------------- tasks ---

    def tasks(self):
        return self.request("GET", "/api/v1/task")

    def task(self, task_id):
        return self.request("GET", "/api/v1/task/" + _quote(task_id))

    def task_delete(self, task_id, with_instances=False):
        path = "/api/v1/task/" + _quote(task_id)
        if with_instances:
            path += "?withInstances=true"
        return self.request("DELETE", path)

    def batch_create(self, name_prefix, count, template=None, image=None,
                     start=None, labels=None, cloud_init=None):
        """Start a batch create task; returns ``{"taskId", ...}``."""
        body = {"namePrefix": name_prefix, "count": int(count)}
        if clone:
            body["clone"] = clone
        if template:
            body["template"] = template
        if image:
            body["image"] = image
        if start is not None:
            body["start"] = "true" if _truthy(start) else "false"
        if labels:
            body["labels"] = dict(labels)
        if cloud_init:
            body["cloudInit"] = cloud_init
        return self.request("POST", "/api/v1/instance/batch", body)

    def wait_task(self, task_id, timeout=600, interval=2):
        """Block until a background task leaves pending/running."""
        deadline = time.monotonic() + timeout
        last = None
        while time.monotonic() < deadline:
            last = self.task(task_id)
            if isinstance(last, dict) and last.get("state") not in ("pending", "running"):
                return last
            time.sleep(interval)
        raise LightStarTimeout("task %s did not finish" % task_id, last)

    # --------------------------------------------------------------- events ---

    def events(self):
        """Yield server-sent events from ``GET /api/v1/events``.

        The generator owns the connection; close it (or break) to disconnect.
        """
        request = urllib.request.Request(self.url + "/api/v1/events", method="GET")
        for key, value in self._auth_headers().items():
            request.add_header(key, value)
        response = urllib.request.urlopen(request, timeout=self.timeout,
                                          context=self._context)
        try:
            for line in response:
                line = line.decode("utf-8", "replace").strip()
                if not line.startswith("data:"):
                    continue
                payload = line[len("data:"):].strip()
                if not payload:
                    continue
                try:
                    yield json.loads(payload)
                except ValueError:
                    yield payload
        finally:
            response.close()
