"""The official Python client for the WeManageIt API.

    from wemanageit import Client

    wmi = Client("https://manage.example.org", api_key)
    job = wmi.run_action("ACTION_ID", {"version": 3, "arguments": {"name": "Ana"}})
    done = wmi.wait_for_job(job["id"])

Every operation an API key may call is a method, named as in ``wmi call`` in
snake case. It uses only the standard library.
"""

import json
import ssl
import time
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Mapping, Optional

from ._operations import Operations

__all__ = ["Client", "ApiError", "Timeout"]
__version__ = "0.1.0"


class ApiError(Exception):
    """A request the API refused, with its status, message and body."""

    def __init__(self, status: int, message: str, body: Any = None):
        super().__init__(f"{status}: {message}")
        self.status = status
        self.message = message
        self.body = body


class Timeout(Exception):
    """An execution did not end in time."""


class Client(Operations):
    """A WeManageIt API client authenticated with an API key (``wmi_…``).

    ``ca_file`` trusts a private certificate authority; ``timeout`` bounds each
    request in seconds.
    """

    def __init__(self, url: str, api_key: str, *, ca_file: Optional[str] = None, timeout: float = 120.0,
                 opener: Optional[urllib.request.OpenerDirector] = None):
        if not api_key:
            raise ValueError("an API key is required")
        self.url = url.rstrip("/")
        self.api_key = api_key
        self.timeout = timeout
        context = ssl.create_default_context(cafile=ca_file) if ca_file else None
        self._opener = opener or urllib.request.build_opener(urllib.request.HTTPSHandler(context=context))

    @staticmethod
    def _path(template: str, params: Mapping[str, str]) -> str:
        for name, value in params.items():
            template = template.replace("{" + name + "}", urllib.parse.quote(str(value), safe=""))
        return template

    def call(self, method: str, path: str, query: Optional[Mapping[str, Any]] = None, body: Any = None) -> Any:
        """Calls any operation and returns its decoded JSON (None when empty)."""
        url = self.url + path
        if query:
            pairs = [(k, str(v).lower() if isinstance(v, bool) else str(v)) for k, v in query.items() if v is not None]
            url += "?" + urllib.parse.urlencode(pairs)
        data = None
        headers = {"Authorization": "Bearer " + self.api_key, "Accept": "application/json", "User-Agent": "wemanageit-python/" + __version__}
        if method != "GET":
            headers["X-WMI-Request"] = "1"
        if body is not None:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
        request = urllib.request.Request(url, data=data, method=method, headers=headers)
        try:
            with self._opener.open(request, timeout=self.timeout) as response:
                raw = response.read()
        except urllib.error.HTTPError as e:
            raw = e.read()
            try:
                decoded = json.loads(raw)
            except ValueError:
                decoded = raw.decode(errors="replace")
            message = decoded.get("error") if isinstance(decoded, dict) else None
            raise ApiError(e.code, message or (decoded if isinstance(decoded, str) and decoded else e.reason), decoded) from None
        return json.loads(raw) if raw.strip() else None

    def wait_for_job(self, job_id: str, timeout: float = 1800, interval: float = 1.0) -> Any:
        """Waits for a queued execution to end and returns it (raises Timeout)."""
        deadline = time.monotonic() + timeout
        while True:
            job = self.call("GET", self._path("/api/jobs/{id}", {"id": job_id}))
            if job.get("state") not in ("pending", "running"):
                return job
            if time.monotonic() > deadline:
                raise Timeout(f"execution {job_id} is still {job.get('state')}")
            time.sleep(interval)
