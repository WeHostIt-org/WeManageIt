# ChatOps

**Notifications → ChatOps** connects WeManageIt to your team's chat. From a channel you allow, people can read status, answer alerts and approvals, restart a container, run an Action and create a Work issue. Alerts can be posted there with buttons.

Supported platforms: Discord, Slack, Telegram, Matrix and Mattermost.

The rules that hold for every command:

- It runs as the person who sent it, with that person's permissions at that moment. Chat never gives anyone more than the app does.
- A chat account does nothing until its owner links it with a one-time code. Names are never matched.
- It is taken only from channels an administrator listed, and only for the commands that channel allows.
- Restarts and runs wait for a confirmation, by default in WeManageIt with a recent sign-in. From Mattermost, every change does, always in WeManageIt.
- It is recorded in the [audit trail](AUDIT.md) with the platform, channel and chat account.

## Before You Start

- WeManageIt needs a public `https` address (**Settings → General**), because chat platforms post to it.
- You need to be an administrator. Inside a [tenant](TENANTS.md), its Owners and Admins manage the tenant's own connections.

## Add a Connection

1. Make a bot or app on the chat platform.
2. In **Notifications → ChatOps**, choose **Add Connection**, pick the platform and fill in its fields.
3. Under **Allowed Channels**, add each channel and tick what it may do.
4. Choose **Save Connection**. The **Set Up** window shows the address the platform posts to and the steps that are left.

| Platform   | What you enter                                                           | On the platform                                                                                                                       |
| ---------- | ------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------- |
| Discord    | Application ID, public key, bot token                                    | Set the Interactions Endpoint URL, invite the bot with the `bot` and `applications.commands` scopes, then choose **Register Command** |
| Slack      | Workspace ID, bot token, signing secret                                  | Add the slash command `/wmi`, turn on Interactivity with the same URL, give the bot `chat:write` and `commands`                       |
| Telegram   | Bot token                                                                | Add the bot to the chats, then choose **Register Webhook**                                                                            |
| Matrix     | Server address, bot user ID, application service token, homeserver token | Register an application service on your homeserver, then invite the bot to the rooms                                                  |
| Mattermost | Server address, bot token, command token                                 | Add the slash command `/wmi` with the method POST, add the bot to the team                                                            |

Tokens and secrets are stored encrypted and are never shown again. When you change the server address, you enter them again, so a stored token never goes to another server.

**The server has a private address** lets a Matrix or Mattermost connection reach a server on your own network. It is not available inside a tenant.

**Allowed Source Addresses** is optional. List the addresses or ranges the platform posts from, such as `203.0.113.7` or `203.0.113.0/24`, and requests from anywhere else are refused. Use it for Mattermost and Matrix servers, whose address you know. Behind a reverse proxy, WeManageIt sees the platform's address only when the proxy is a [trusted proxy](AUTHENTICATION.md).

### Channel IDs

Send `whoami` to the bot in the channel. The answer has the channel's ID, even before the channel is listed.

### What a Channel May Do

| Choice                                  | Commands                                                       |
| --------------------------------------- | -------------------------------------------------------------- |
| Read Status                             | `status`                                                       |
| List Alerts                             | `alerts`                                                       |
| Read On Call                            | `oncall`                                                       |
| Show Charts                             | `chart`                                                        |
| Acknowledge, Silence and Resolve Alerts | `ack`, `silence`, `resolve`, and the buttons on alert messages |
| Restart Containers                      | `restart`                                                      |
| Run Allowed Actions and Procedures      | `run`, for the ones you choose                                 |
| Answer Approvals                        | `approvals`, `approve`, `deny`                                 |
| Create Work Issues                      | `issue`                                                        |

## Link Your Chat Account

1. In **Notifications → ChatOps**, choose **Link Chat Account**.
2. Send the command it shows to the bot, from your own chat account. The code works once, for 10 minutes, and only on the connection you made it for. Making another code ends the one before it.

Send the code in a private chat with the bot: whoever sends it acts as you. If the bot answers **Not Linked**, it says why: the code is not whole, has expired, is for another connection, or there were too many tries. **Recent Commands** shows the reason too. Send `unlink`, or choose **Unlink**, to stop. Administrators can unlink anyone. A disabled WeManageIt account stops working in chat at once.

## Commands

On Discord, Slack, Telegram and Mattermost, start with `/wmi`. On Matrix, start with `!wmi`. Put names with spaces in quotes.

Discord lists each command under `/wmi` with its own inputs, such as `/wmi status` or `/wmi chart`, so names need no quotes there. Only the values of `run` are typed as `name=value`. A connection set up before this had one `/wmi` command with a text to type; it changes by itself the first time someone uses it, or when you choose **Register Command** again.

| Command                                           | What it does                                                                                      |
| ------------------------------------------------- | ------------------------------------------------------------------------------------------------- |
| `help`                                            | The commands this channel allows                                                                  |
| `link <code>`, `unlink`, `whoami`                 | Your chat account                                                                                 |
| `status [server or monitor]`                      | Servers, monitors and open alerts, or one of them                                                 |
| `alerts`                                          | Open alerts you may see, critical first                                                           |
| `oncall`                                          | Who is on call now                                                                                |
| `chart <server> cpu\|memory\|disk\|load [6h]`     | A small chart from [Observe](OBSERVABILITY.md), up to 7 days                                      |
| `ack <alert>`                                     | Acknowledges the alert's incident. Without an incident it tells the channel you are looking at it |
| `silence <alert> [1h]`                            | Silences an alert from an Observe rule                                                            |
| `resolve <alert>`                                 | Resolves an alert                                                                                 |
| `page <policy or schedule> <message>`             | Pages on-call: opens an [incident](INCIDENTS.md#paging) with an escalation policy or a schedule   |
| `restart <server>/<container>`                    | Restarts a container                                                                              |
| `run <Action or Procedure> [name=value …]`        | Runs one the channel allows                                                                       |
| `approvals`, `approve <id>`, `deny <id> [reason]` | [Approvals](APPROVALS.md) waiting for you                                                         |
| `issue <project key> <summary>`                   | Creates a [Work](WORK.md) issue                                                                   |

Only you see the answers on Discord, Slack and Mattermost. On Telegram and Matrix everyone in the chat sees them.

`page` needs the operator role, as **Page On-Call** does in the app, and has its limit of 20 new pages in 10 minutes. When a policy and a schedule share a name, the policy is paged.

Values you give to `run` are passed on but never repeated or recorded. They do stay in the chat platform's own history, so do not put secrets in them.

## Confirmations

`restart` and `run` answer with a link. It opens **Waiting for Your Confirmation** in WeManageIt, where you confirm with a sign-in from the last five minutes. The link itself gives nothing: only the person who sent the command can confirm it, once, within 10 minutes.

An administrator can choose **With a Button in Chat** for a connection instead. Whoever holds a linked chat account can then confirm without signing in to WeManageIt.

`approve` and `deny` always ask for a button press. Approvals that need a person in the app, such as those with step-up or four-eyes rules, are answered there: the bot sends the link.

**Mattermost is different.** Its commands name the person who sent them but do not prove it: whoever has the command token can write any name. So on Mattermost every change (`ack`, `silence`, `resolve`, `page`, `restart`, `run`, `approve`, `deny` and `issue`) is confirmed in WeManageIt by the person named, and **With a Button in Chat** is not offered. Reading commands answer only the person named. Keep the command token secret, make a new one if it was seen, and allow only your server's address.

What the channel allows and what you may do are checked again when you confirm. If either changed, the command is refused.

Freeze windows, protection rules and required approvals apply as they do in the app.

## Alerts With Buttons

1. In **Notifications → Channels**, choose **Add Channel** and the kind **ChatOps Channel**.
2. Pick a channel of a connection, and choose which alerts it receives, as for any other [Channel](ALERTS.md).

When the ChatOps channel allows alert actions, messages have **Acknowledge**, **Silence 1 Hour** (for alerts from Observe rules) and **Resolve**. On Matrix the message shows the commands instead. A change of level, an acknowledged incident and other news go to the message's thread, and resolving edits the message.

A message has the alert's title, text and server. Other details stay in the app.

Alerts are posted from the platform only. Tenants' connections take commands.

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
| Mattermost | The command token; buttons carry WeManageIt's own signature                         |

Requests older than five minutes are not taken, and each is taken once. Mattermost sends no time that can be checked. Its buttons work only under their own message, for 8 hours, or for the person who got the answer, for 10 minutes.

Addresses, links and mentions inside alert texts and names are written so that chat does not turn them into links or notify anyone.

## If Something Does Not Work

- **The platform says the address did not respond.** Check that WeManageIt's public address is reachable from the platform and that the connection is on.
- **Refused an unverified request** shows on the connection. The signing secret, public key or command token does not match the platform's. Enter it again.
- **This channel is not on the connection's list.** Add the ID from the answer to the connection.
- **You do not have permission for this operation.** The linked WeManageIt account does not have the right. Ask an administrator, as in the app.
