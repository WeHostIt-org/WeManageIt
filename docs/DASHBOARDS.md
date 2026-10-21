# Dashboards

The **Dashboard** area, first in the workspace switcher, holds your own dashboards. Each one is a grid of boxes (widgets) that you choose, size and place yourself. The design and the plan for later phases are in [design/dashboard-workspace.md](design/dashboard-workspace.md).

## Your dashboards

- The first time you open Dashboard, pick a template. **Operator home** shows what Overview shows, as widgets you can change. **Blank** starts empty.
- The strip above a dashboard lists your dashboards. Each one has its own link, `#dashboard/<name>`.
- **Manage dashboards** lets you create, rename, copy, reorder and delete dashboards, choose your default dashboard, and choose whether WeManageIt opens on Overview or on your dashboard after you sign in. Overview stays the start page until you change it.
- Dashboards are private: nobody else sees yours, administrators included. Each person can keep up to 100, with up to 150 widgets each.

## Editing

Choose **Edit**. While editing:

- **Add widget** opens the widget list, which you can search. A new widget goes in the first free space, and its settings open straight away.
- **Move or resize** a widget with the mouse, pen or touch. To move it, drag its grip. To resize it, drag the corner at the bottom right. Widgets snap to the grid, and the others move out of the way.
- **With the keyboard**, focus a widget's grip and press Space. The arrow keys then move it, Shift+arrow keys resize it, Space puts it down, and Escape puts it back. Each step is announced.
- **Each widget's menu** has Settings, **Move or resize…**, Lock position, Duplicate and Remove. **Move or resize…** offers sizes S, M, L and XL and one step in each direction, so you never need to drag.
- Undo and Redo work until you choose **Done**, which saves, or **Cancel**, which drops the changes.

The grid has 12 columns on wide screens, 8 on tablets, 4 on small tablets and 1 on phones. Rows are 2.5 rem tall, so they grow with your text size. A layout you arrange at one width is kept for that width only ("Own layout for tablets"). **Use automatic layout here** goes back to the layout worked out from the wide one.

If the dashboard was saved in another window while you were editing, saving fails and offers **Reload**.

## Widgets

| Widget | Shows |
|---|---|
| Estate summary | Environments, servers, open alerts, image updates and needs attention. Administrators also get executions, schedules, expiring certificates and backups. |
| Needs attention | The attention queue, critical items first, each with a link to review it. |
| Verdict | One sentence: "All systems normal", or what is wrong. |
| Continue working | Pages and resources you opened recently in this browser. |
| My approvals | Approvals waiting for an answer, and whether you may answer them. |
| Servers | Servers with their state, CPU, memory, disk and last check-in, optionally by tag or only those with a problem. |
| Open alerts | Open alerts by level. |
| Monitor list | Uptime monitors with their state, recent checks, 24-hour uptime and response time. |
| Clock | The time and date, optionally in up to six other time zones. |
| Text | Markdown you write in the widget's settings. |
| Notes | Markdown notes you edit in place with **Edit notes**, without entering edit mode. |
| Bookmarks | Links in folders. |
| Section heading | A heading, and an optional note, that divides a dashboard. |
| Group | Up to eight widgets in one box, behind tabs or one above another. |

## Data and permissions

A dashboard stores only its settings. Its widgets' data is read when the dashboard opens and again every refresh interval (Settings → General) while the page is visible.

Core makes those reads **as you**, through the same API, permission checks and filtering as every other page. A widget therefore shows only what you may see, and says "Not available to you" when you may not read its source. Widgets that use the same data share one read.

## API

| Route | What it does |
|---|---|
| `GET /api/dashboards`, `POST /api/dashboards` | List your dashboards. Create one: blank, from a `template`, or a copy of one of yours (`from`). |
| `GET`, `PUT`, `DELETE /api/dashboards/{id}` | Read (by ID or link name), save (with the current `version`; a stale version gets 409), delete. |
| `PUT /api/dashboards/order` | Put your dashboards in a new order. |
| `GET`, `PUT /api/dashboards/preferences` | Your default dashboard and start page. |
| `GET /api/dashboards/widgets`, `GET /api/dashboards/templates` | The widget catalog and the templates, limited to what your role may add. |
| `GET /api/dashboards/{id}/data` | The data for a dashboard's widgets: each read once, made as you. `widgets=<id,id>` limits it to those widgets. |
| `GET /api/dashboards/data?type=&config=` | The data for one widget that is not saved yet. |

A layout is `{ "lg": [{ "i": "<widget id>", "x": 0, "y": 0, "w": 6, "h": 8 }], "md": [...] }`. `x` and `w` are in columns; `y` and `h` are in rows. `lg` must place every widget. `xl`, `md`, `sm` and `xs` appear only for widths someone arranged themselves.
