#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: status_page
short_description: Manage a WeManageIt status page
description:
  - "A status page with its groups of monitors."
  - "Objects are found by slug."
version_added: "0.2.0"
options:
  slug:
    description: "Its address below /status/."
    type: str
    required: true
  title:
    description: "The title visitors see."
    type: str
  name:
    description: "Its name inside WeManageIt; the title if left out."
    type: str
  description:
    description: "A text below the title."
    type: str
  footer:
    description: "A text at the bottom."
    type: str
  theme:
    description: "auto, light or dark."
    type: str
  published:
    description: "Show it to visitors."
    type: bool
    default: false
  options:
    description: "What it shows, as the API names it."
    type: dict
  css:
    description: "Extra CSS."
    type: str
  groups:
    description: "Groups with name and monitors, each with a monitorId."
    type: list
    elements: dict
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
- name: Status page
  wemanageit.wemanageit.status_page:
    slug: example
    title: example
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("status_page")


if __name__ == "__main__":
    main()
