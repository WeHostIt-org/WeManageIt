# Getting Started with Flows and the Builder

This guide walks through building a Flow on the Builder canvas, testing it, running it and following its runs. [Flows](FLOWS.md) is the reference: every option, the API and the limits. [Flow Nodes](flow-nodes/README.md) has a page for each node.

## What a Flow Is

A **Flow** is a set of **nodes** joined by **connections**. A run starts at a **trigger** node and moves along the connections. Data travels as **items**: each item is a JSON object (and, optionally, files). A node takes the items that reach its input, does its work once per item or once for all of them, and sends items out on its outputs. An If node, for example, sends each item to its True or False output, and only the nodes connected to that output see it.

Flows live in an [automation workspace](WORKSPACES.md). Each workspace has its own Flows, folders, members and trash.

## What You Can Do

Your role in the workspace decides what the Flows page lets you do:

- **Viewers** open Flows read-only and follow their Executions.
- **Operators** also run them, cancel runs and retry runs from a node.
- **Developers and workspace admins** also create, edit, test, delete and restore them.

The Flows list shows your access to each Flow (**Edit**, **Run** or **View**). When you can't edit a Flow, a chip under its name says **Read Only · You can run this Flow** (or **view**), and the editing controls are hidden. Folder and item permissions can raise or lower your access to one Flow; see [Flows: Permissions](FLOWS.md#permissions).

## Create a Flow

1. Open **Automation → Flows** and choose the workspace at the top of the sidebar.
2. Choose **New Flow**. It makes a Builder Flow; **New Flow ▾ → Outline Flow** makes a Flow of steps in a list instead.
3. Give it a name and, if you like, a description.
4. Choose **Create**. Every later save keeps a version, listed on the **Versions** tab.

A new Flow starts with a **Start** node, the trigger for running it by hand, from a Schedule or through the API.

## Start From a Template or an Import

**New Flow ▾ → From a Template…** opens the template gallery. **Built-in** has templates for common jobs, such as approving and then running an Action, or opening an incident when a Flow fails. **Workspace Library** has the templates saved in this workspace. Choose a template to preview its nodes, what you will set and the permissions its WeManageIt nodes run with, then choose **Use Template**. It opens as a new, unsaved Flow; save it to keep it.

To add a template to the library, open a Builder Flow and choose **Save as Template**, or choose a built-in and **Copy to Library**. Developers and workspace admins save, edit, archive and restore the library's templates; every member can use them. A template keeps the nodes and their settings but never Credentials, pinned data, the Error Flow or password fields.

**New Flow ▾ → Import…** imports an OpenFlow document, or, on the **n8n JSON** tab, workflows exported from n8n. Paste the exported JSON or choose the file, then choose **Check**. The report lists each node, what it becomes and any notes. Nodes with no equivalent stay on the canvas as disabled placeholders with their connections, so you can replace them. Credentials are never imported: the report names the slots to fill. See [Flows: Import From n8n](FLOWS.md#import-from-n8n) for what each node becomes.

## Add and Connect Nodes

The **Flow** tab has three views of the same Flow: **Builder** (the canvas), **Outline** (the nodes in run order, handy on a phone) and **JSON**.

On the canvas:

- **Add a node** from the node panel on the left: drag it onto the canvas, or click it to add it after the selected node, already connected. The search box finds a node by name.
- **Connect two nodes** by dragging from an output on the right of one node to an input on the left of another. Dropping a connection on empty canvas opens the node panel to add a node there.
- **Select** a node to open its details on the right. Enter or a double-click opens them expanded.
- **Tidy Up** lays the Flow out from left to right. **Group** (Ctrl+G) frames nodes together, and **Note** adds a sticky note.
- **Undo** and **Redo** (Ctrl+Z, Ctrl+Shift+Z) keep the last 100 changes while the Flow is open.

The Builder refuses a connection that would make a loop, connect a node to itself, or lead into a trigger, and says why.

## Set Up a Node

A node's details have three tabs:

- **Input:** the items that reached the node in the run shown on the canvas.
- **Settings:** the node's parameters, the Credentials it uses and **Node Settings**: whether it runs once or per item, what happens on an error, retries, and whether it is disabled.
- **Output:** the items it sent out, on each of its outputs.

Items show as a **Schema** of their fields, a **Table** or **JSON**.

## Use Data From Earlier Nodes

Any text parameter can hold an expression between `{{` and `}}`. `{{ $json.host }}` reads the `host` field of the current item, and `{{ $("Fetch Servers").item.json.name }}` reads a field of the matching item of an earlier node.

The quickest way to write one is to drag a field from the **Input** tab onto a parameter. While you type, the parameter shows its value for the first item of the last run, so you can check it before running again. The full list of what expressions can use is in [Flows: Expressions](FLOWS.md#expressions).

## Test Your Flow

- **Test** runs the editor's version without saving it. The canvas shows each node's state and item counts as it runs.
- **Run This Node** (Shift+Enter, or in node details) runs one node, reusing the last run's results for the nodes before it. **Run to Here** runs the Flow from its trigger up to that node.
- **Pin Data** on a node's Output keeps its items, so later tests use them instead of running the node again. This helps with nodes that are slow or that change something. Pinned data is saved with the Flow but ignored by real runs.

Testing needs edit access, because a test runs what is in the editor.

## Run It and Follow Its Runs

- **Run** runs the saved version. Save first; **Run** asks for the Flow's inputs, if it has any.
- The **Executions** drawer under the canvas (E opens and closes it) lists the runs, newest first, and follows each new one while **Latest** is on. Each run shows a timeline of its nodes; click a row to see that node's items.
- **Retry** runs a finished run again from a node you choose, and earlier nodes keep their results. **Cancel** stops a run that is still going.
- The search box looks through the saved outputs and errors of the Flow's runs.
- **Copy to Editor** pins a past run's items in the editor, so you can test with the same data.

A run shows **waiting** while it waits for an Approval or a Wait node. It carries on by itself once the Approval is answered or the wait is over.

## Start Runs Automatically

- **Webhook** and **Form** nodes start a run for each request to their URL, below `/r` and `/form`. Save the Flow to create the URL.
- A **WeManageIt Event** trigger starts the Flow when something happens in WeManageIt, such as an incident opening ([WeManageIt nodes](FLOWS-WMI-NODES.md#wemanageit-event-trigger)).
- **Schedules** run a Flow at set times ([Schedules](SCHEDULES.md)).

Runs that a Flow's own triggers start act with the rights of **whoever last saved the Flow**. The Flow's **Settings** tab names that person under **Automatic Runs**. If they can no longer run the Flow, its triggers stop starting runs until someone who can saves it again.

## Use Credentials

Nodes that call other systems, such as **HTTP Request**, take a **Credential** for the account they sign in with. Pick one in the node's Settings. The secret never appears in the Flow, its items or its runs. You need use access to a Credential to run with it; see [Credentials](CREDENTIALS.md).

## When Something Fails

- In **Node Settings**, **On error** chooses whether a failing node stops the run, lets it continue, or sends the error to an extra Error output that you can connect.
- **Retries** in Node Settings try a node again before giving up.
- In the Flow's **Settings**, **Retry failed runs** retries a whole run later, and **Error Flow** names another Flow to start when a run fails for good.
- An **On Failure** trigger runs the nodes after it when a node fails the run.

## Whose Rights a Run Uses

A run acts with the rights of its owner, never more: the person who ran, tested or retried it, or, for the Flow's own triggers, whoever last saved the Flow. The owner needs run access when the run starts and again whenever it continues, for example after an Approval. Nodes that change WeManageIt itself (Procedures, Stacks, Servers, incidents and the like) can do only what the owner could do in the app. See [Flows: Who a Run Acts As](FLOWS.md#who-a-run-acts-as).

## Keyboard Shortcuts

| Key | Does |
|---|---|
| Enter | Opens the selected node's details, expanded |
| Shift+Enter | Runs the selected node |
| Esc | Closes expanded node details |
| E | Opens or closes the Executions drawer |
| Ctrl+G, Ctrl+Shift+G | Groups and ungroups the selected nodes |
| Ctrl+Z, Ctrl+Shift+Z | Undo and redo |
| Ctrl+C, Ctrl+V | Copy and paste nodes, between Flows too |
