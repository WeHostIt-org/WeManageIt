# AI Sessions

An AI Session makes or changes one script, Flow or app by conversation. You describe what you want, the model works on a draft, and you see the draft and its preview beside the conversation. Nothing in the workspace changes until you save. Open the page from **Automation**, **AI Sessions**.

Developers, Admins and owners of a workspace use sessions, with the **Use AI** right of [AI permissions](AI.md). A session belongs to the person who started it; nobody else sees it.

## Start a Session

**New Session** asks for:

| Setting | Notes |
|---|---|
| What Do You Want to Make? | The first message. Attach pictures, such as a sketch, and text files. |
| Work On | A new app, script or Flow, or one that exists in the workspace. |
| Framework | For a new app: React, Svelte or plain TypeScript. |
| Workspace | This one, or a new [fork](DELIVERY.md#forks) of it. In a fork the session works on the fork's copy, and you merge the fork when it is right. |
| Model Credential, Model | One of the model Credentials the workspace offers. |
| Skills | The workspace's [skills](#ai-in-this-workspace) that fit the work. Untick the ones you do not want. |

You can have several sessions at once. They go on working while you look at another one or close the page, and the list shows which are **Working**, **Ready**, **Saved** or **Failed**, and which one **Asks You** something. The list of a workspace also has the sessions in forks started from it.

## Work in a Session

- **Ask for a change** goes to the model with Enter; Shift and Enter starts a new line. Drop or paste files to attach them. **Stop** ends the model's turn and keeps what it did so far.
- **Attachments.** Up to 10 a message: PNG, JPEG, GIF or WebP pictures of up to 5 MB, and text files of up to 256 KB. Click a picture to enlarge it.
- **Preview** shows an app as it runs, a Flow as a diagram, or a script's text. **Run Preview** runs a script or Flow with the inputs you give; **Build Again** builds an app.
- **Changes** compares every file or Flow step with the saved version.
- **Runs** lists the preview jobs that the model and you started, with their arguments, result and output.
- **Discard** puts the draft back to the saved version. The conversation stays.
- **Save as New Version** saves the draft through the same checks as the editor, as you. A new item asks for its name first. An app is saved, not deployed: deploy it from its editor. When someone else saved the item since the session began, you are asked before you save over it; their version stays in the history.

The pencil changes the title, model and skills, and shows the tokens used. The bin deletes the session with its conversation and unsaved draft.

## Preview Jobs

A preview job runs the draft without saving it, as the person whose session it is, for at most five minutes. The model starts them to test its work, and reads the result and the output.

- **Scripts** follow the workspace's [isolation](SCRIPT-ISOLATION.md) rules. People who are not instance administrators need a process or container sandbox for them.
- **Flows.** In a preview the model starts, steps that change things are skipped. A preview you start does everything the Flow does.
- **Apps** are built and shown in a sandboxed frame. Backends in a preview run as the person who looks at it. Apps with packages are built for instance administrators only, as [everywhere else](APPS.md).

A job can still change what its code reaches, so read the draft before you run it against real systems.

## The AI Panel in the Editors

**AI** in the script editor and in an app's **Code** tab opens the same sessions beside the code. The panel sends the editor's text, saved or not, with your message. What the model makes appears as a **Proposed Change**: **Accept** puts it in the editor, **Discard** drops it. You then test and save as usual. **Continue in AI Sessions** opens the conversation on its own page. Flows have [Build with AI](FLOWS-AI.md#build-with-ai) in their editor.

## AI in This Workspace

**Workspace Settings**, **Open AI Settings** says what sessions may use. Workspace administrators change it; a fork follows the workspace it came from. Agents in Flows keep their own settings.

| Setting | Notes |
|---|---|
| Show AI Sessions | Off hides the page and the panel for everyone in the workspace, and refuses their API. Sessions are kept. |
| Model Credentials | The ones sessions offer. None ticked offers all of the workspace's. |
| Tokens per Session | A session stops when it has used this many; 2,000,000 at first. |
| Run Preview Jobs | Off lets sessions write drafts but not run them. |
| Read This Workspace | Lets the model list and read the workspace's scripts and Flows, and the names and types of its resources. It never reads a secret. |
| Web Search | The provider's own web search, where it has one. Off at first. |
| Integrations | MCP servers whose tools sessions may call, with all tools, only some, or all except some. |
| Skills | Instructions a session reads: always, for one kind of work, or when their description fits. |

An MCP tool acts with the server's Credential, outside the draft: offer only the tools that sessions should be able to use without asking.

## Limits

A turn ends after 30 minutes or 60 rounds of the model. A draft holds up to 4 MB. A session that was working when Core restarted is marked failed with that reason; send a message to go on. Drafts, messages and attachments are encrypted in the database.

## API

`GET` and `POST /api/ai-sessions` list and start sessions; `GET`, `PUT` and `DELETE /api/ai-sessions/{id}` read, change and delete one. Below a session are `messages`, `stop`, `runs`, `discard`, `save` and `attachments/{attachment}`. `GET` and `PUT /api/ai-sessions/settings` hold a workspace's settings, and `/api/ai-sessions/skills` its skills. See the [API reference](API.md).
