#!/usr/bin/python
# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.

from __future__ import absolute_import, division, print_function

__metaclass__ = type

DOCUMENTATION = r"""
module: alert_rule
short_description: Manage a WeManageIt alert rule
description:
  - "A rule that evaluates metric or log queries and raises alerts, or records a metric."
  - "Objects are found by title."
version_added: "0.2.0"
options:
  title:
    description: "The rule's title."
    type: str
    required: true
  kind:
    description: "alert or record."
    type: str
    choices: [alert, record]
    default: "alert"
  group:
    description: "The evaluation group: name and intervalSeconds."
    type: dict
  queries:
    description: "The queries and expressions, each with a refId."
    type: list
    elements: dict
  condition:
    description: "The refId that decides; the last query if left out."
    type: str
  condition_mode:
    description: "presence raises whenever a series exists."
    type: str
  for:
    description: "How long it must hold before it raises, such as 5m."
    type: str
    default: "0s"
  keep_firing_for:
    description: "How long it keeps firing after it stops holding, such as 10m."
    type: str
    default: "0s"
  no_data_state:
    description: "NoData, Alerting, OK or KeepLast."
    type: str
    default: "NoData"
  exec_error_state:
    description: "Error, Alerting, OK or KeepLast."
    type: str
    default: "Error"
  labels:
    description: "Labels of its alerts, which Alerters can match."
    type: dict
  annotations:
    description: "Texts of its alerts, such as summary."
    type: dict
  record:
    description: "For a record rule: metric and from."
    type: dict
  mute_windows:
    description: "IDs of windows in which it stays quiet."
    type: list
    elements: str
  paused:
    description: "Stop evaluating it."
    type: bool
    default: false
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
- name: Alert rule
  wemanageit.wemanageit.alert_rule:
    title: example
    group: {}
    queries: []
"""

RETURN = r"""
object:
  description: The object as WeManageIt returns it, without secrets.
  returned: when present
  type: dict
"""

from ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run


def main():
    run("alert_rule")


if __name__ == "__main__":
    main()
