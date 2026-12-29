# YOLO Mode

Normally the [assistant](AI-ASSISTANT.md) asks you before every change. In YOLO Mode it acts for you without asking each
time: in one conversation, for a set time, up to a spending cap. It is off until an administrator allows it.

It changes who is asked, never what is allowed. The assistant still acts as you, with your rights. The AI
[permission rules](AI.md), the act tier, usage limits, change freezes, the audit log and the
[kill switches](KILL-SWITCHES.md) all still apply.

## Allowing it

**Artificial Intelligence → Policy → YOLO Mode**, for administrators:

- **Who May Turn It On**: administrators, or administrators and chosen groups. They also need the Use AI and Act with
  AI rights, and the act tier has to be on.
- **Longest Time**: 15 minutes, 1 hour or 4 hours.
- **Most It May Spend Each Time**, in US dollars.
- **Also Ask Before**: running saved Scripts and Flows, and restarting containers on production Servers (those tagged
  `prod` or `production`). Both ask unless you clear them.

Letting it do more needs a recent sign-in. Turning it off ends every one that is on.

**On Right Now** lists everyone who has it on, how they confirmed it, the time left and what it did, with a button to
end it. What the conversation is about stays private to its person.

## Turning it on

In the assistant, choose **Turn On YOLO Mode…**. Core checks each step in order; none can be skipped.

| Step | With a password here | With SSO only |
| --- | --- | --- |
| 1 | Choose how long and how much | Choose how long and how much |
| 2 | Agree to three statements | Agree to three statements |
| 3 | Enter your password | Type YOLO MODE |
| 4 | | Confirm once more, after three seconds |

The password is always asked, however recently you signed in, and wrong ones count towards the same lockout as sign-in.
People with SSO only who are not administrators may also be asked to sign in again. API keys, tokens and AI clients
over [MCP](MCP.md) can never turn it on, and it never applies to them.

## What runs and what still asks

| Runs without asking | Always asks |
| --- | --- |
| Restarting containers (production Servers, if allowed) | Deleting or destroying anything |
| Running backup policies | Restoring over live data |
| Resolving alerts, acknowledging incidents | Access, permissions, secrets, AI settings |
| Drafting private dashboards and paused alert rules | Saving new or changed Scripts and Flows |
| Saved Scripts and Flows, if allowed | Plans, which are for you to read |

A tool that is not known to be safe to run always asks. Most of what always asks is something the assistant has no tool
for today; the rule is there for when it does. A saved Script or Flow can do anything its author wrote, deleting
included: that is why running them asks unless an administrator clears it.

The assistant reads logs, alerts and pages that others can write to, and text in them may try to steer it. It is told to
treat them as data, but in YOLO Mode nobody checks each step. Keep it short, and keep watching.

## When it ends

By itself when the time runs out, when it reaches the spending cap, or when the sign-in it was turned on with ends. Or
at once with **End Now** in the banner on every page, by an administrator, when the policy is turned off, or with a kill
switch. An action already running finishes. The chat then sums up how long it lasted, what ran without asking, what
asked, and what it spent.

The cap counts the model's price for replies in the conversation. A reply that is being written when the cap is reached
is finished and counted. Local models cost nothing, and with a cloud model whose price is not known everything asks.
AI steps inside a Flow it starts count against your usage limits, not this cap.

## In the audit log

Turning it on (`ai.yolo.on`) and off (`ai.yolo.off`), changes to its policy (`ai.yolo.policy`), and each tool it ran
(`ai.mcp.call`, with the reason "ran in YOLO Mode"), all under your name.
