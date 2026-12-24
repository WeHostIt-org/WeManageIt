#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: tenant
short_description: Manage a WeManageIt tenant
description:
  - "A tenant's record. Destroying it only forgets it here: suspending, archiving and deleting a tenant and its data are done in WeManageIt."
  - "Objects are found by slug."
version_added: "0.2.0"
options:
  slug:
    description: "Its short name, which never changes."
    type: str
    required: true
  name:
    description: "Its name."
    type: str
  owner_contact:
    description: "Whom to reach."
    type: str
  external_ref:
    description: "Its ID in another system."
    type: str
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
- name: Tenant
  wemanageit.wemanageit.tenant:
    slug: example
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
    run("tenant")


if __name__ == "__main__":
    main()
