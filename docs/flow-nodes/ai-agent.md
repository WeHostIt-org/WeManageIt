# AI Agent

AI Agent gives each item to a model with tools. The model may call the tools, read their results and call more, until it answers or reaches a limit. Its tools are the nodes connected to its **Tools** handle, at the bottom of the node: HTTP Request, Code, the data nodes, Run Flow, Run Action, the WeManageIt nodes, [MCP Client](mcp-client.md) nodes and [Vector Store Query](vector-store-query.md), the agent's retriever ([Retrieval in Flows](../FLOWS-RAG.md)). It can remember conversations and stream its reply to a [Chat](chat-trigger.md) node's page or widget.

A saved agent from the [Agent Library](../AGENT-LIBRARY.md#configurations) can give its settings and tools instead: choose it under **Configuration**. **Stay on version** (`configurationVersion`) keeps the node on one version.

Providers, keys, prices and limits are described in [AI in Flows](../FLOWS-AI.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Configuration (`configuration`) | A saved agent from the Agent Library. Its credential, model, system prompt, limits and web search replace the node's own, and its tools are added. | none |
| Model Credential (`credential`) | Required. An AI provider Credential: Anthropic, OpenAI, xAI Grok, DeepSeek, Mistral, Google Gemini, Ollama or an OpenAI-compatible endpoint. | none |
| Model (`model`) | Required. The provider's model name. | `claude-sonnet-5-5` |
| Effort (`effort`) | For Claude models: `low`, `medium`, `high`, `xhigh` or `max`. Empty is the model's default. | empty |
| Max reply tokens (`maxTokens`) | 1 to 128,000. | 16,000 |
| Temperature (`temperature`) | 0 to 2, for providers that take one. Never sent to Claude models. | empty |
| Web Search (`webSearch`) | Lets the model search the web with its provider's own search; see [Web Search](../FLOWS-AI.md#web-search). | off |
| Searches per reply (`webSearches`) | With Web Search: the most searches in one reply, 1 to 50, for Anthropic and OpenAI. | 5 |
| Search only these domains (`searchDomains`) | With Web Search: such as `example.com`. Gemini takes none. | all |
| Never search these domains (`blockDomains`) | With Web Search, for Anthropic and xAI. Use one of the two lists. | none |
| System prompt (`system`) | How the agent should behave. | A short operator-assistant prompt |
| Prompt (`prompt`) | Required. The message for the model. | `{{ $json.chatInput }}` |
| Memory (`memory`) | `none`, or `conversation`: keep each session's turns for later runs. | `none` |
| Session key (`sessionKey`) | With memory: which conversation the item belongs to. | `{{ $json.sessionId }}` |
| Turns to remember (`memoryTurns`) | With memory: how many earlier exchanges go back to the model, 1 to 100. | 10 |
| Forget after idle days (`retainDays`) | With memory: a session idle this long starts afresh; its turns are archived, not deleted. Empty keeps it while the Flow exists. | empty |
| Tools for this run (`enabledTools`) | Which connected tools the run may use; see [Choosing Tools per Run](#choosing-tools-per-run). | all |
| Tool rounds (`maxRounds`) | How many times the model may call tools for one item, 1 to 50. | 10 |
| Time limit (seconds) (`timeLimit`) | How long one item may take, 10 to 1,800. | 300 |
| Tool result limit (KiB) (`toolResultKb`) | Each tool result is cut to this size before it goes back to the model, 1 to 1,024. | 64 |
| Stream the reply (`stream`) | Send the reply as it is written to a Chat page, the widget, or a streaming Route. | on |
| Input token budget (`maxInputTokens`) | The most input tokens (cached ones included) one item's run may use, over every tool round. Empty has no budget of its own. | empty |
| Output token budget (`maxOutputTokens`) | The most output tokens one item's run may use, over every tool round. | empty |
| Reply as (`output`) | `text`, or `json`: a reply of the JSON schema below, in `json`. | `text` |
| JSON schema (`schema`) | With `json`: the reply's shape, as a JSON schema (the same editor as [LLM Call](llm-call.md)'s). | none |
| Ask for JSON with (`jsonMode`) | With `json`: `auto`, `native`, `tool` or `prompt`; see [JSON Replies](#json-replies). | `auto` |

## Tools

Connect a node's top handle to the agent's **Tools** handle. The node becomes one of the agent's tools: it no longer runs in the Flow's order, and it has no other connections. Triggers, Loop Over Items, Merge and Respond to Webhook cannot be tools.

A tool node has these settings in Node Details:

| Setting | Does |
|---|---|
| Tool name | The name the model calls it by: letters, digits, `_` and `-`. Empty is the node's name in snake case, such as `restart_stack`. |
| Tool description | What the tool does, for the model. Empty is the node's **Notes**, or else the node type's description (Vector Store Query and AI Agent have descriptions of their own). |
| Tool inputs | The arguments the model gives: a name, a type (`string`, `number`, `integer`, `boolean`, `object` or `array`), a description and whether it is required. The node's parameters read them as `{{ $tool.input.<name> }}`. Empty means none, except for Vector Store Query, which takes a required `query`, and AI Agent, which takes a required `task`. |
| Require approval | Ask a person before each call. |

A tool call runs the node once with the agent's item as its input, and its first output becomes the tool's result. Each call is recorded as a node run of its own, at the path `<agent>[<item>]><tool>`, so Executions shows every call with its input and output. A failed call goes back to the model as an error, and the model may try something else.

Core checks the model's input against the tool's inputs before the call. A call with a missing or wrongly typed input is not made, and the model is told what was wrong.

### Agents as Tools

An AI Agent can be a tool of another. Connect its top handle to the first agent's **Tools**, and connect its own tools to its **Tools** handle. The first agent gives it a `task` in words; it works on that alone, with its own model, system prompt, tools and limits, and gives back its reply (the JSON reply when it has a schema), with the pages it cited. It sees nothing else of the first agent's conversation, and every call is a conversation of its own. Leave its **Prompt** as it is to use the task, or write one that uses `{{ $tool.input.task }}`.

Agents go up to four deep, counting the first; Save refuses a Flow that goes deeper, or in a circle. The time an inner agent takes counts toward the outer one's **Time limit**, and each agent has its own token budget and its own `ai.call` audit entry. Only the first agent's reply streams. A tool of an inner agent that needs an approval asks for it, and the whole run waits.

### Choosing Tools per Run

**Tools for this run** names the connected tools a run may use, so one agent can serve several purposes. Give an expression that makes a list, such as `{{ $json.tools }}`, or names with commas. A name is the tool's name for the model; the name of an MCP Client node (in snake case, or its tool name) stands for all of its server's tools. Empty, or a value that is missing, is every tool; an empty list is none. A name that is not a tool of the agent fails the node, so a misspelled one is noticed.

This limits what the model is offered. It never adds a tool that is not connected.

### Approvals

WeManageIt nodes that make changes always ask for an approval, as they do anywhere in a Flow. Tools with **Require approval**, and the This WeManageIt MCP tools that make changes, ask too. The run waits until someone decides, with the agent's conversation kept, then:

- **approved:** the call is made and the agent carries on.
- **rejected:** the model is told the operator declined the call, and carries on without it.

Tools act as the run's owner. The agent can never do more than the person the run acts as.

## Input and Output

- **Inputs:** `main`, one run per item.
- **Outputs:** `main`, one item per input item:

```json
{
  "output": "Two of three containers are healthy…",
  "stopReason": "end",
  "model": "claude-sonnet-5-5",
  "usage": {"calls": 3, "inputTokens": 4812, "outputTokens": 611, "cacheReadTokens": 3900, "cacheWriteTokens": 0, "costUsd": 0.016},
  "toolCalls": [{"tool": "search_inventory", "callId": "toolu_…", "input": {"query": "billing"}, "output": "…", "durationMs": 412}],
  "sessionId": "c1f…"
}
```

With **Reply as** `json`, the item also has `json`, the reply as JSON, and `output` is that JSON as text. With **Web Search**, `sources` lists the pages the replies cite, as `{"title", "url"}`, and `usage` has `webSearches`. With a token budget, `usage` has `budget`, such as `{"inputTokens": 50000}`.

`stopReason` is `end`, or `max_rounds` when the agent ran out of tool rounds before answering. `usage` adds up the item's model calls; `costUsd` is left out when the model has no price. `toolCalls` lists each call with its input and its result or error, cut to 2,000 characters. A model that refuses the request fails the node with an error that says so, and the run takes its normal error path.

## JSON Replies

With **Reply as** `json`, the agent's final reply must be JSON that fits **JSON schema**. It can still call tools first. **Ask for JSON with** says how the model is asked:

| Mode | How |
|---|---|
| `auto` | `native` for Anthropic, OpenAI, xAI, Mistral and Gemini; `tool` for DeepSeek, Ollama and OpenAI-compatible endpoints. If the provider turns down the schema (a 400 or 422 answer), the run switches to `tool` and asks again. |
| `native` | The provider's own structured output: Anthropic's output format, OpenAI's `response_format` JSON schema, Gemini's `responseSchema`. |
| `tool` | The agent gets one more tool, `final_answer`, whose input is the reply, and is told to call it once it has the answer. A reply that is not an object is wrapped as `{"value": …}`, and unwrapped again. The call is not a tool call in `toolCalls`. |
| `prompt` | The schema is added to the system prompt, and the model is told to reply with only JSON. A reply with words around the JSON, or in a code fence, still reads. |

Whichever way, Core reads the reply and checks it against the schema: types, required properties, `additionalProperties`, `enum` and `const`, lengths, sizes and ranges, `pattern`, `items`, and `allOf`, `anyOf` and `oneOf`. When it does not fit, the model is told what is wrong (such as `$.host: should be string`) and asked once more; if the second reply does not fit either, the node fails with an error that says so. Conversation memory keeps the JSON as the reply.

## Token Budget

**Input token budget** and **Output token budget** limit one item's run of the agent, over every model call of its tool loop, the JSON retry included.

- Before each call, Core checks what the run has used. Once a budget is used up, the run stops: the node fails with an error such as `token budget reached: the agent used 51200 input tokens of its budget of 50000, over 6 model calls, before it finished`.
- Each call's reply is capped at what is left of the output budget, so output never passes it. The call that passes the input budget finishes, and no call is made after it.
- With **On error** set to **Error output**, the item goes to the error output instead, with the usage: `{"error": {"message": "…", "node": "Agent", "usage": {"calls": 6, "inputTokens": 51200, …}}}`. The run log says the same.
- Every call also counts against the workspace's monthly AI usage limits ([AI in Flows](../FLOWS-AI.md#usage-limits)), whichever is reached first.

## Memory

With **Memory** set to `conversation`, each run's exchange is kept for its session: the prompt, the tool calls and their results, and the reply. The next run with the same session key starts with the last **Turns to remember** exchanges. Turns are stored encrypted, without the model's thinking. **Clear Conversation** in Node Details archives a session's turns; they are not deleted. A Chat node's signed-in sessions are their user's own.

## Limits

- Each item may use **Tool rounds** rounds of tool calls and **Time limit** seconds.
- Each item may use its **Input token budget** and **Output token budget**, when set.
- At most 128 tools, from nodes and MCP servers together.
- Each call counts against the workspace's AI usage limits. A call over a limit fails the node; see [AI in Flows](../FLOWS-AI.md#usage-limits).

[Flow Nodes](README.md)
