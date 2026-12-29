# Instructions and Memory

**Artificial Intelligence → Memory** is where you tell the [assistant](AI-ASSISTANT.md) how to work with you, and see or
change everything it remembers. It applies to the built-in assistant only, not to AI clients over [MCP](MCP.md) or AI
steps in Flows.

## What It Follows First

1. **Security rules and permissions.** Built in. Nothing below can change them.
2. **For Everyone**: instructions administrators write.
3. **Shared Memory**: facts about your organization, such as which Servers are production.
4. **My Instructions**: how you like to work.
5. **My Memory**: what it learned from you.

When two disagree, the higher one wins. None of 2 to 5 gives anyone more rights: WeManageIt checks permissions, approvals
and spending limits itself, whatever the text says.

## My Instructions

Up to 4,000 characters, used in every conversation while the box is ticked. Everyone can read the administrators'
instructions on the same page.

## My Memory

The assistant keeps a short fact or preference when you ask it to, or when you tell it something lasting about how you
work. You see it under the reply as **Remembered**, with a button to forget it. **Read 2 Memories** under a reply shows
which ones it was given.

- **Remember things from my conversations**: off, nothing new is saved and what is there is not used.
- **Ask me before saving each one**: each waits for you to keep it. The assistant always asks when it read something
  else for that reply, such as a log or an alert, so that text in there cannot slip in a memory of its own.
- **Edit**, **Forget** (with Undo for 10 minutes) and **Forget Everything**, which cannot be undone.
- You can keep 200 memories of up to 500 characters. A reply reads the newest ones, up to 8,000 characters.

Forgetting a memory does not change your earlier conversations; [clear those](AI-ASSISTANT.md) separately.

## Shared Memory

Administrators add facts for everyone. Anyone else can suggest one, on the page or by asking the assistant, and it is used
once an administrator approves it.

## Temporary conversations

**Temporary Conversation** in the assistant starts one that uses no memory, saves none and is not in your list. It is
deleted when you leave it, or within a day if you just close the page. Instructions still apply, and anything the
assistant changes is still in the audit log.

## For administrators

**For Everyone** holds the instructions for everyone, with the last 50 versions under **Earlier Versions**, and what
people may use: their own instructions, their own memory, temporary conversations, and suggesting shared memories. Unused
memories are forgotten after 1 year, 90 days or never.

You see how many memories each person has, never what they say.

## How it is kept

Instructions and memories are encrypted in the database. Text that looks like a password or key is refused, and what goes
to a cloud provider is masked like the rest of a conversation ([Redaction](AI.md#redaction)). When someone's account is
deleted, theirs are too. The audit log records changes to shared memories, instructions for everyone and what people may
use (`ai.memory.*`), without their text.
