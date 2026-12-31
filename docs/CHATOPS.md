# ChatOps

**Notifications → ChatOps** connects WeManageIt to your team's chat. From a channel you allow, people can read status, answer alerts and approvals, move incidents on, start or restart a container, deploy a Stack, run an Action and create a Work issue. Alerts can be posted there with buttons. You can add your own commands and choose how the bot's messages look.

Supported platforms: Discord, Slack, Telegram, Matrix and Mattermost.

The rules that hold for every command:

- It runs as the person who sent it, with that person's permissions at that moment. Chat never gives anyone more than the app does.
- A chat account does nothing until its owner links it with a one-time code. Names are never matched.
- It is taken only from channels an administrator listed, and only for the commands that channel allows.
- Restarts, deployments, backups, runs and kill switches wait for a confirmation, by default in WeManageIt with a recent sign-in. From Mattermost, every change does, always in WeManageIt.
- It is recorded in the [audit trail](AUDIT.md) with the platform, channel and chat account.

## Before You Start

- WeManageIt needs a public `https` address (**Settings → General**), because chat platforms post to it.
- You need to be an administrator. Inside a [tenant](TENANTS.md), its Owners and Admins manage the tenant's own connections.

## Add a Connection

1. Make a bot or app on the chat platform.
2. In **Notifications → ChatOps**, choose **Add Connection**, pick the platform and fill in its fields.
3. Under **Allowed Channels**, add each channel and tick what it may do.
4. Choose **Save Connection**. The **Set Up** window shows the address the platform posts to and the steps that are left.

| Platform   | What you enter                                                           | On the platform                                                                                                                                                                                       |
| ---------- | ------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Discord    | Application ID, public key, bot token                                    | Set the Interactions Endpoint URL, invite the bot with the `bot` and `applications.commands` scopes and the Send Messages, Embed Links and Attach Files permissions, then choose **Register Command** |
| Slack      | Workspace ID, bot token, signing secret                                  | Add the slash command `/wmi`, turn on Interactivity with the same URL, give the bot `chat:write`, `commands` and `files:write`                                                                        |
| Telegram   | Bot token                                                                | Add the bot to the chats, then choose **Register Webhook**                                                                                                                                            |
| Matrix     | Server address, bot user ID, application service token, homeserver token | Register an application service on your homeserver, then invite the bot to the rooms                                                                                                                  |
| Mattermost | Server address, bot token, command token                                 | Add the slash command `/wmi` with the method POST, add the bot to the team                                                                                                                            |

Tokens and secrets are stored encrypted and are never shown again. When you change the server address, you enter them again, so a stored token never goes to another server.

**The server has a private address** lets a Matrix or Mattermost connection reach a server on your own network. It is not available inside a tenant.

**Allowed Source Addresses** is optional. List the addresses or ranges the platform posts from, such as `203.0.113.7` or `203.0.113.0/24`, and requests from anywhere else are refused. Use it for Mattermost and Matrix servers, whose address you know. Behind a reverse proxy, WeManageIt sees the platform's address only when the proxy is a [trusted proxy](AUTHENTICATION.md).

### Channel IDs

Send `whoami` to the bot in the channel. The answer has the channel's ID, even before the channel is listed.

### What a Channel May Do

| Choice                                  | Commands                                                       |
| --------------------------------------- | -------------------------------------------------------------- |
| Read Status                             | `status`, `updates`                                            |
| List Alerts                             | `alerts`, `silences`                                           |
| Read On Call                            | `oncall`, and reading with `incident`                          |
| Show Charts                             | `chart`                                                        |
| Acknowledge, Silence and Resolve Alerts | `ack`, `silence`, `resolve`, and the buttons on alert messages |
| Move Incidents On                       | `incident <number> acknowledge` and the other steps            |
| Page On-Call                            | `page`                                                         |
| Restart Containers                      | `restart`                                                      |
| Start and Stop Containers               | `start`, `stop`                                                |
| Read Container Logs                     | `logs`                                                         |
| Deploy Stacks                           | `deploy`                                                       |
| Run Backups                             | `backup`                                                       |
| Run Allowed Actions and Procedures      | `run`, for the ones you choose                                 |
| Answer Approvals                        | `approvals`, `approve`, `deny`                                 |
| Create Work Issues                      | `issue`                                                        |
| Use Kill Switches                       | `killswitch`                                                   |

After an upgrade, a channel allows nothing new that changes something. Tick it there or under **Access**.

## Link Your Chat Account

1. In **Notifications → ChatOps**, choose **Link Chat Account**.
2. Send the command it shows to the bot, from your own chat account. The code works once, for 10 minutes, and only on the connection you made it for. Making another code ends the one before it.

Send the code in a private chat with the bot: whoever sends it acts as you. If the bot answers **Not Linked**, it says why: the code is not whole, has expired, is for another connection, or there were too many tries. **Recent Commands** shows the reason too. Send `unlink`, or choose **Unlink**, to stop. Administrators can unlink anyone. A disabled WeManageIt account stops working in chat at once.

## Commands

On Discord, Slack, Telegram and Mattermost, start with `/wmi`. On Matrix, start with `!wmi`. Put names with spaces in quotes.

Discord lists each command under `/wmi` with its own inputs, such as `/wmi status` or `/wmi chart`, so names need no quotes there. `start`, `stop` and `logs` are under `/wmi container`, and `updates` and `silences` under `/wmi list`. A connection set up before this had one `/wmi` command with a text to type; it changes by itself the first time someone uses it, or when you choose **Register Command** again.

| Command                                                                | What it does                                                                                                |
| ---------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------- |
| `help`                                                                 | The commands this channel allows                                                                            |
| `link <code>`, `unlink`, `whoami`                                      | Your chat account                                                                                           |
| `status [server or monitor]`                                           | Servers, monitors and open alerts, or one of them                                                           |
| `alerts`                                                               | Open alerts you may see, critical first                                                                     |
| `updates`                                                              | Images with an update available                                                                             |
| `silences`                                                             | What is silenced now, and until when                                                                        |
| `incident [number]`                                                    | Open incidents, or one of them                                                                              |
| `incident <number> acknowledge\|investigate\|mitigate\|resolve [note]` | Moves an [incident](INCIDENTS.md) on                                                                        |
| `oncall`                                                               | Who is on call now                                                                                          |
| `chart <server> cpu\|memory\|disk\|load [6h]`                          | A chart from [Observe](OBSERVABILITY.md), up to 7 days                                                      |
| `ack <alert>`                                                          | Acknowledges the alert's incident. Without an incident it tells the channel you are looking at it           |
| `silence <alert> [1h]`                                                 | Silences an alert from an Observe rule                                                                      |
| `resolve <alert>`                                                      | Resolves an alert                                                                                           |
| `page <policy or schedule> <message>`                                  | Pages on-call: opens an [incident](INCIDENTS.md#paging) with an escalation policy or a schedule             |
| `restart <server>/<container>`                                         | Restarts a container                                                                                        |
| `start <server>/<container>`, `stop <server>/<container>`              | Starts or stops a container                                                                                 |
| `logs <server>/<container> [lines]`                                    | The end of a container's log, up to 50 lines                                                                |
| `deploy <Stack>`                                                       | Deploys a [Stack](STACKS.md) again as it is saved                                                           |
| `backup [policy]`                                                      | Runs a backup policy now. Without a name it lists them                                                      |
| `killswitch [switch or all]`                                           | Shows the [Kill Switches](KILL-SWITCHES.md), or stops one or everything. They are turned back on in the app |
| `run <Action or Procedure> [name=value …]`                             | Runs one the channel allows                                                                                 |
| `approvals`, `approve <id>`, `deny <id> [reason]`                      | [Approvals](APPROVALS.md) waiting for you                                                                   |
| `issue <project key> <summary>`                                        | Creates a [Work](WORK.md) issue                                                                             |

Only you see the answers on Discord, Slack and Mattermost. On Telegram and Matrix everyone in the chat sees them.

`page` needs the operator role, as **Page On-Call** does in the app, and has its limit of 20 new pages in 10 minutes. When a policy and a schedule share a name, the policy is paged.

`logs` is shown only to you where the platform can do that, even when the channel is the default. Passwords and tokens that look like ones are hidden, but a log can hold anything: allow it only in channels where that is fine.

### Suggestions and Forms

- **Discord suggests names while you type:** servers, containers, Stacks, alerts, incidents and more. It lists only what you may see.
- **A command sent without what it needs opens a form** on Discord, Slack and Mattermost. This works for `page`, `issue`, `run` with an Action's name, and your own commands. On Telegram and Matrix the bot says how to type it.
- An alert's button that runs a command asks only for what the alert does not say.
- Discord forms have at most five fields. A command that needs more is typed there.

### When It Is Done

A command that starts an execution, such as `run`, `deploy` or `backup`, says so at once and again when it ended: finished, failed or cancelled, and how long it took. The output stays in the app. Discord lets a private answer change for 15 minutes only, so a longer execution is not reported there.

### Charts

Charts are sent as pictures, with their numbers as a description for people who do not see them. Where the platform refuses the picture, you get a line of blocks instead. That is also so for private answers on Mattermost, which take no files.

Values you give to `run` are passed on but never repeated or recorded. They do stay in the chat platform's own history, so do not put secrets in them.

## Your Own Commands

An administrator can add commands, such as `/clear-cache`. A command runs one Action, Procedure or Flow, posts a saved reply, or runs a built-in command under your own name. For branches and conditions, build a Flow and let the command run it.

1. In **Notifications → ChatOps → Commands**, choose **New Command**. Or choose **Make a Chat Command** on an Action, a Procedure or a Flow.
2. Enter its name and what it does, and add an input for each value it asks for.
3. Tick the channels that take it. With none ticked, nobody can use it.
4. Choose **Save Draft**, then **Publish**. Nothing changes in chat before that.

**A Built-In Command** of yours is a line such as `restart {container}` or `page Shop {message}`. An input's name in braces stands for its value, and fixed words stay as they are, so `/wake` can always start one container. The channel must allow the built-in command too, and it is confirmed as that one is.

There can be 80 commands with up to 10 inputs each. An input is a text, a number, yes or no, one of your choices, a server, a container, a website or a Stack. Servers and the like are matched only among those the person may see.

| Setting             | What it does                                                                                       |
| ------------------- | -------------------------------------------------------------------------------------------------- |
| WeManageIt Group    | Only members of this group can use the command. They still need permission for what it runs        |
| Confirm             | As the connection says, in WeManageIt, with a button in chat, or by a second person                |
| Wait Between Uses   | How long everyone waits after a use                                                                |
| Who Sees the Answer | The person who asked, or the channel. Refusals stay with the person where the platform can do that |

**A second person** is anyone else in the channel who may use the command. They press the button, and it runs as the person who asked. It is not available on Mattermost, which does not prove who presses.

The same settings hold for the built-in commands: open one under **Commands** to turn it off or narrow it. `help`, `link`, `unlink` and `whoami` always work.

How people send your commands:

| Platform   | How                                                                                                               |
| ---------- | ----------------------------------------------------------------------------------------------------------------- |
| Discord    | `/clear-cache`, with its inputs. Publishing registers it; Discord may take a few minutes to show it               |
| Slack      | `/wmi clear-cache …`. For `/clear-cache`, add that slash command to your Slack app too, with the same Request URL |
| Telegram   | `/clear_cache …`. Telegram has no dashes in commands, so they become underscores                                  |
| Matrix     | `!wmi clear-cache …`                                                                                              |
| Mattermost | `/wmi clear-cache …`                                                                                              |

In a typed command, give the inputs in order or as `name=value`.

**Try It As** checks a saved command for a linked person in a channel, step by step, and says what stops it. Nothing runs.

### Command Packs

**Add a Pack** adds ready-made commands to the draft, for you to change as you like:

- **On-Call:** who is on call, paging, open alerts, and taking and resolving incidents.
- **Web Hosting:** check a site, deploy, restart, read a log, back up and list updates.
- **Game Servers:** start, stop, restart, read the log and see how busy the machine is.

The window says what the channels you tick do not allow yet.

**Export Commands** saves your commands to a file, without their channels and groups. **Add a Pack → From a File** reads it, here or in another WeManageIt. Commands that run an Action, a Procedure or a Flow come in turned off, because those can be different ones there: choose what each runs, then turn it on.

### Drafts and Versions

Commands, message designs and defaults share one draft. The bar at the top lists what is not published yet. **Publish** needs a recent sign-in and is recorded in the audit trail. The last 50 published versions are kept under **Commands**; **Restore to Draft** brings one back for you to publish.

What channels allow of the built-in commands, under **Access**, changes when you save it, without publishing.

## Message Looks

Under **Messages**, design alerts that open, alerts that resolve, answers, confirmations and errors: the title, the text, a color, and for alerts which facts and buttons they show. A kind you have not designed is sent as standard, and **Restore Standard** goes back to that.

- Fields such as `{{.title}}` are filled in when the message is sent.
- A confirmation always shows what is being confirmed, even when your text leaves it out.
- Alert buttons can run one of your commands, with the alert's server filled in, or start a [Runbook](RUNBOOKS.md). **Linked Runbook** starts the one linked to what the alert is about, and shows only when there is one. A channel shows only the buttons it allows.
- **Chart of CPU, Memory or Disk** adds a picture of the last six hours to alerts about a server's use. Other alerts have none.
- When a Channel in Notifications uses a template, the template's words are kept. The design's color, facts and buttons still apply.
- If a design cannot be filled in or the platform refuses it, the standard message is sent.
- Discord shows colors and facts only when the bot has the Embed Links permission. Without it they become text. Telegram, Matrix and Mattermost get facts as lines.

**Send Test** posts the design with sample values to a channel.

## Confirmations

`restart`, `start`, `stop`, `deploy`, `backup`, `run` and stopping with `killswitch` answer with a link. It opens **Waiting for Your Confirmation** in WeManageIt, where you confirm with a sign-in from the last five minutes. The link itself gives nothing: only the person who sent the command can confirm it, once, within 10 minutes.

An administrator can choose **With a Button in Chat** for a connection instead. Whoever holds a linked chat account can then confirm without signing in to WeManageIt.

`approve` and `deny` always ask for a button press. Approvals that need a person in the app, such as those with step-up or four-eyes rules, are answered there: the bot sends the link.

**Mattermost is different.** Its commands name the person who sent them but do not prove it: whoever has the command token can write any name. So on Mattermost every change, also acknowledging an alert or creating an issue, is confirmed in WeManageIt by the person named, and **With a Button in Chat** is not offered. Reading commands answer only the person named. Keep the command token secret, make a new one if it was seen, and allow only your server's address.

What the channel allows and what you may do are checked again when you confirm. If either changed, the command is refused.

Freeze windows, protection rules and required approvals apply as they do in the app.

## Alerts With Buttons

1. In **Notifications → Channels**, choose **Add Channel** and the kind **ChatOps Channel**.
2. Pick a channel of a connection, and choose which alerts it receives, as for any other [Channel](ALERTS.md).

When the ChatOps channel allows alert actions, messages have **Acknowledge**, **Silence 1 Hour** (for alerts from Observe rules), **Resolve** and, when a Runbook is linked to what the alert is about, **Start Runbook**. On Matrix the message shows the commands instead. A change of level, an acknowledged incident and other news go to the message's thread, and resolving edits the message.

A message has the alert's title, text and server. Other details stay in the app.

Alerts are posted from the platform only. Tenants' connections take the built-in commands.

## Inside a Tenant

A tenant has its own connections, linked accounts and activity on its **ChatOps** tab. `status` and `restart` work on the tenant's own servers and containers. Other commands are not available there. Where a tenant's [security policy](TENANTS.md) requires more than the linked account can show, such as an allowed address, commands are refused.

## Limits and Records

- Each person can send 20 commands a minute, each channel 120 and each connection 240. Accounts that are not linked share 120 of their own, so they cannot use up the others. Five wrong link codes a minute block linking for that minute.
- A request that cannot be verified is refused and shown on the connection. After 30 of them in a minute, an address gets no answer but "too many requests" until the next minute.
- Refusals of accounts that are not linked are recorded once a minute for each account. For something that is not a command, only its first word is kept.
- **Recent Commands** lists the last 200 commands. They are kept 90 days. The audit trail has all of them as `chatops.command`, and the change itself under the person's name with the chat source.

## How Requests Are Verified

| Platform   | Check                                                                                   |
| ---------- | --------------------------------------------------------------------------------------- |
| Discord    | Ed25519 signature over the timestamp and body                                           |
| Slack      | HMAC-SHA256 signature over the timestamp and body, and the workspace                    |
| Telegram   | The secret token WeManageIt made when it registered the webhook, and the message's time |
| Matrix     | The homeserver token, and the event's time                                              |
| Mattermost | The command token; buttons and forms carry WeManageIt's own signature                   |

Requests older than five minutes are not taken, and each is taken once. Mattermost sends no time that can be checked. Its buttons work only under their own message, for 8 hours, or for the person who got the answer, for 10 minutes.

Addresses, links and mentions inside alert texts and names are written so that chat does not turn them into links or notify anyone.

## If Something Does Not Work

- **The platform says the address did not respond.** Check that WeManageIt's public address is reachable from the platform and that the connection is on.
- **Refused an unverified request** shows on the connection. The signing secret, public key or command token does not match the platform's. Enter it again.
- **This channel is not on the connection's list.** Add the ID from the answer to the connection.
- **Your own command does not show in Discord.** Publish it, then look at what the bots said on the page. Discord can take a few minutes; restarting the Discord app helps.
- **A chart comes as blocks instead of a picture.** The bot needs Attach Files on Discord or `files:write` on Slack. Slack asks you to install the app again after a new scope.
- **You do not have permission for this operation.** The linked WeManageIt account does not have the right. Ask an administrator, as in the app.
