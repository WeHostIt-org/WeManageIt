#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: shared_variable
short_description: Manage a WeManageIt shared Configuration variable
description:
  - "A variable of Shared Configuration that stacks can use. Give a secret through secret_value, which never reaches the state."
  - "Objects are found by name."
version_added: "0.2.0"
options:
  name:
    description: "The variable's name."
    type: str
    required: true
  value:
    description: "A value anyone who may read the settings can see, or a bao:// reference."
    type: str
  secret_value:
    description: "A secret value. Set secret to true with it."
    type: str
  secret:
    description: "Never show the value again."
    type: bool
    default: false
  reference:
    description: "The value is a bao:// reference."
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
- name: Shared Configuration variable
  wemanageit.wemanageit.shared_variable:
    name: example
    secret_value: "{{ vault_value }}"
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("shared_variable")


if __name__ == "__main__":
    main()
