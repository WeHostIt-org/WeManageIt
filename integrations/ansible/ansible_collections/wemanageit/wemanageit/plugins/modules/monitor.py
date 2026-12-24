#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: monitor
short_description: Manage a WeManageIt uptime monitor
description:
  - "An uptime monitor of any type, journeys included. Put passwords, tokens, headers and bodies in secret_spec, never in spec."
  - "Objects are found by name."
version_added: "0.2.0"
options:
  name:
    description: "The monitor's name."
    type: str
    required: true
  type:
    description: "Such as http, port, ping, dns, journey or group."
    type: str
  spec:
    description: "The type's settings, such as url."
    type: dict
  secret_spec:
    description: "Settings merged into spec that are secret, such as headers or auth."
    type: dict
  description:
    description: "A note."
    type: str
  interval_seconds:
    description: "Seconds between checks."
    type: int
    default: 60
  retry_interval_seconds:
    description: "Seconds between retries."
    type: int
    default: 60
  max_retries:
    description: "Failures in a row before it is down."
    type: int
    default: 1
  resend_every:
    description: "Remind after this many failed checks; 0 notifies once."
    type: int
    default: 0
  active:
    description: "false pauses it."
    type: bool
    default: true
  parent_id:
    description: "The group it belongs to."
    type: str
  proxy_id:
    description: "The proxy it uses."
    type: str
  alerters:
    description: "IDs of the Alerters it tells."
    type: list
    elements: str
  tags:
    description: "Its tags: objects with id and value."
    type: list
    elements: dict
  resource:
    description: "For types that watch something WeManageIt runs: kind and id."
    type: dict
  vantage:
    description: "Where it is checked from: where, agents, any, tag and quorum."
    type: dict
  cert_expiry:
    description: "Warn before its certificate expires."
    type: bool
    default: true
  domain_expiry:
    description: "Warn before its domain expires."
    type: bool
    default: false
  update_secrets:
    description: "Secrets cannot be compared, as WeManageIt never returns them. on_create sends them for a new object or together with another change; always sends them on every run."
    type: str
    choices: [on_create, always]
    default: on_create
  state:
    description: "Whether it should exist."
    type: str
    choices: [present, absent]
    default: present
  url:
    description: Core's address. Defaults to WMI_URL.
    type: str
  api_key:
    description: An administrator's API key. Defaults to WMI_API_KEY.
    type: str
  validate_certs:
    description: Check Core's certificate.
    type: bool
    default: true
  ca_path:
    description: A PEM bundle to trust. Defaults to WMI_CA_FILE.
    type: path
  timeout:
    description: Seconds to wait for an answer.
    type: int
    default: 60
notes:
  - Supports check mode.
author: WeManageIt contributors
"""

EXAMPLES = r"""
- name: Uptime monitor
  wemanageit.wemanageit.monitor:
    name: example
    type: example
    secret_spec: { url: "{{ vault_value }}" }
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("monitor")


if __name__ == "__main__":
    main()
