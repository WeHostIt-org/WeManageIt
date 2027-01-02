# Automation: Windmill parity design notes

> **Status:** Built — sections 1–3 (resources and secrets, object storage, data tables and pipelines) are built (v1.19.0, the Automation stack !137 merged through !190); low-code apps, AI-assisted development, AI agents and the component catalog followed by v1.50.0. User docs: [Apps](../../APPS.md), [AI Sessions](../../AI-SESSIONS.md), [Agent Library](../../AGENT-LIBRARY.md), [Component Catalog](../../COMPONENT-CATALOG.md), [Connection resources](../../AUTOMATION-RESOURCES.md), [Object storage](../../AUTOMATION-STORAGE.md), [Data tables](../../AUTOMATION-DATA-TABLES.md), [Pipelines](../../AUTOMATION-PIPELINES.md).

Short design notes for the remaining Automation sections of the [feature checklist](../../FEATURE-CHECKLIST.md#automation). They apply the [Automation design plan](../../AUTOMATION-DESIGN-PLAN.md) and the [Graphite evolution](../graphite-evolution/README.md) direction to one section each. The checklist stays the source of scope; a note records what one change builds, what it leaves out and why.

The sections are built in dependency order, each as its own merge request into the Automation master branch:

| Order | Section | Checklist | Depends on |
|---|---|---|---|
| 1 | Connection resources and secrets | WMI-0912–0926 | Shared configuration, the secret store |
| 2 | Object storage and files | WMI-0903–0911 | Typed resources (storage connections) |
| 3 | Data tables and pipelines | WMI-0867–0902 | Typed resources (database connections), storage |
| 4 | Low-code apps | WMI-0811–0823 | Apps, data tables |
| 5 | AI-assisted development | WMI-0824–0836 | AI providers |
| 6 | AI agents | WMI-0837–0866 | AI providers, Flows, resources |
| 7 | Component catalog | WMI-1041, WMI-1043 | Every item kind above |

## Shared rules

- Everything lives in an [automation workspace](../../WORKSPACES.md): items get the workspace's catalog, folders, permissions, tags, search and trash, and the API checks workspace roles on every request. Hidden buttons are not enforcement.
- Secrets are sealed on Core with the existing secret store, never returned to the browser, and masked in persisted job output.
- AI features use one provider configuration per installation. Keys are sealed, the default models are the latest Claude models, and every tool an agent or AI session can call is checked against the caller's permissions. Tools with side effects wait for an approval.
- No fabricated results: an unsupported provider, runtime or backend is absent or explained, never shown as working.
