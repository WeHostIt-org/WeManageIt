#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: flow
short_description: Manage a WeManageIt flow
description:
  - "A Flow with its steps. Values of Credentials are never part of a Flow: it refers to them by ID."
  - "Objects are found by name."
version_added: "0.2.0"
options:
  name:
    description: "The Flow's name."
    type: str
    required: true
  description:
    description: "What it does."
    type: str
  workspace_id:
    description: "Its workspace; the default workspace if left out."
    type: str
  kind:
    description: "graph, or openflow for a list of steps."
    type: str
    default: "graph"
  graph:
    description: "Nodes and edges of a graph Flow, as Export writes them."
    type: dict
  definition:
    description: "The steps of an openflow Flow."
    type: dict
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
- name: Flow
  wemanageit.wemanageit.flow:
    name: example
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("flow")


if __name__ == "__main__":
    main()
