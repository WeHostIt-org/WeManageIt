#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: alerter
short_description: Manage a WeManageIt alerter
description:
  - "Where alerts are sent. The destination can hold secrets, so it is write-only."
  - "Objects are found by name."
version_added: "0.2.0"
options:
  name:
    description: "A unique name."
    type: str
    required: true
  kind:
    description: "Such as slack, discord, email, ntfy or webhook."
    type: str
  destination:
    description: "The kind's settings, such as url."
    type: dict
  enabled:
    description: "Whether it sends."
    type: bool
    default: true
  min_level:
    description: "The lowest level it sends."
    type: str
    choices: [info, warning, critical]
    default: "warning"
  types:
    description: "Alert types it sends; all if left out."
    type: list
    elements: str
  allow:
    description: "Only alerts about these: objects with kind and id."
    type: list
    elements: dict
  block:
    description: "No alerts about these."
    type: list
    elements: dict
  send_resolved:
    description: "Also tell when an alert is over."
    type: bool
    default: true
  uptime_default:
    description: "Tick it on new uptime monitors."
    type: bool
    default: false
  ai_digests:
    description: "Let people send their AI digests through it."
    type: bool
    default: false
  technical_details:
    description: "Put errors, addresses, server names and links into uptime messages. Left out, chat channels get plain messages that customers can read."
    type: bool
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
- name: Alerter
  wemanageit.wemanageit.alerter:
    name: example
    kind: example
    destination: { url: "{{ vault_value }}" }
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("alerter")


if __name__ == "__main__":
    main()
