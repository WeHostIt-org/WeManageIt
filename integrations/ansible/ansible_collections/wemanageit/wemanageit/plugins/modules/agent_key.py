#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: agent_key
short_description: Manage a WeManageIt agent key
description:
  - "An onboarding key that lets servers enroll with the agent. The key itself is returned once and kept in the state as a sensitive value: use short-lived keys with a use limit, and an encrypted state. Every change replaces the key; destroying it revokes the key, and enrolled servers stay."
  - "Objects are found by name."
version_added: "0.2.0"
options:
  name:
    description: "What the key is for."
    type: str
    required: true
  days:
    description: "Days until it expires, 1 to 365."
    type: int
  max_uses:
    description: "How many servers it may enroll; 0 is no limit."
    type: int
    default: 1
  tags:
    description: "Tags its servers get."
    type: list
    elements: str
  auto_approve:
    description: "Let its servers receive work at once, without approval."
    type: bool
    default: false
  server_name:
    description: "The only server name it enrolls. Needs max_uses 1."
    type: str
  server_kind:
    description: "The only kind it enrolls."
    type: str
    choices: [docker, kubernetes]
  uptime:
    description: "Make its servers uptime vantage points."
    type: bool
    default: false
  for_tenant:
    description: "The number of the tenant its servers belong to, for good; 0 is the platform."
    type: int
    default: 0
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
- name: Agent key
  wemanageit.wemanageit.agent_key:
    name: example
    days: 7
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
key:
  description: "The key, returned once when it is created."
  returned: when created
  type: str
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("agent_key")


if __name__ == "__main__":
    main()
