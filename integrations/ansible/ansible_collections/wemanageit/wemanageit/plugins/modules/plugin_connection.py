#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: plugin_connection
short_description: Manage a WeManageIt plugin connection
description:
  - "The settings of an installed plugin. Every value is write-only. Destroying it only forgets it here: the plugin keeps its settings until it is removed."
  - "Objects are found by plugin_id."
version_added: "0.2.0"
options:
  plugin_id:
    description: "The installed plugin's ID."
    type: str
    required: true
  values:
    description: "The plugin's fields by ID, each a string."
    type: dict
  update_secrets:
    description: "Secrets cannot be compared, as WeManageIt never returns them. on_create sends them for a new object or together with another change; always sends them on every run."
    type: str
    choices: [on_create, always]
    default: on_create
  state:
    description: "Whether it should exist. This object is not removed by absent, which fails."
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
- name: Plugin connection
  wemanageit.wemanageit.plugin_connection:
    plugin_id: example
    values: { url: "{{ vault_value }}" }
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("plugin_connection")


if __name__ == "__main__":
    main()
