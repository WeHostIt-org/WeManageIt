# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
"""Shared WeManageIt API client for the wemanageit.wemanageit modules."""

from __future__ import absolute_import, division, print_function

__metaclass__ = type

import json
import os
import time

from ansible.module_utils.six.moves.urllib.error import HTTPError
from ansible.module_utils.six.moves.urllib.parse import quote
from ansible.module_utils.urls import open_url

COMMON_ARGS = dict(
    url=dict(type="str"),
    api_key=dict(type="str", no_log=True),
    validate_certs=dict(type="bool", default=True),
    ca_path=dict(type="path"),
    timeout=dict(type="int", default=60),
)


class WeManageItError(Exception):
    def __init__(self, status, message, body=None):
        super(WeManageItError, self).__init__("WeManageIt returned %s: %s" % (status, message))
        self.status = status
        self.message = message
        self.body = body


def path_escape(value):
    return quote(str(value), safe="")


class WeManageIt(object):
    """Calls the WeManageIt API with an API key (WMI_URL and WMI_API_KEY by default)."""

    def __init__(self, module):
        self.module = module
        params = module.params
        self.url = (params.get("url") or os.environ.get("WMI_URL") or "").rstrip("/")
        self.key = params.get("api_key") or os.environ.get("WMI_API_KEY") or ""
        if not self.url.startswith(("https://", "http://")):
            module.fail_json(msg="Set url (or WMI_URL) to Core's http or https address")
        if not self.key:
            module.fail_json(msg="Set api_key (or WMI_API_KEY) to an API key")
        self.validate_certs = params.get("validate_certs", True)
        self.ca_path = params.get("ca_path") or os.environ.get("WMI_CA_FILE")
        self.timeout = params.get("timeout") or 60

    def request(self, method, path, body=None):
        headers = {"Authorization": "Bearer " + self.key, "Accept": "application/json"}
        data = None
        if method != "GET":
            headers["X-WMI-Request"] = "1"
        if body is not None:
            headers["Content-Type"] = "application/json"
            data = json.dumps(body)
        try:
            response = open_url(
                self.url + path,
                method=method,
                data=data,
                headers=headers,
                validate_certs=self.validate_certs,
                ca_path=self.ca_path,
                timeout=self.timeout,
                follow_redirects="none",
            )
            text = response.read()
        except HTTPError as e:
            text = e.read() if hasattr(e, "read") else b""
            try:
                payload = json.loads(text)
            except ValueError:
                payload = text.decode("utf-8", "replace") if isinstance(text, bytes) else text
            message = payload.get("error") if isinstance(payload, dict) else payload
            raise WeManageItError(e.code, message or e.reason, payload)
        if not text:
            return None
        try:
            return json.loads(text)
        except ValueError:
            return text.decode("utf-8", "replace") if isinstance(text, bytes) else text

    def wait(self, job_id, timeout=1800):
        """Waits for a queued execution and returns its final state."""
        deadline = time.time() + timeout
        while True:
            job = self.request("GET", "/api/jobs/" + path_escape(job_id))
            if job.get("state") not in ("pending", "running"):
                return job
            if time.time() > deadline:
                self.module.fail_json(msg="Timed out waiting for execution %s" % job_id, job=job)
            time.sleep(1)

    def environments(self):
        return self.request("GET", "/api/environments") or []

    def environment_id(self, name_or_id):
        for env in self.environments():
            if name_or_id in (env.get("id"), env.get("name")):
                return env["id"]
        self.module.fail_json(msg="No environment or server named %s" % name_or_id)
