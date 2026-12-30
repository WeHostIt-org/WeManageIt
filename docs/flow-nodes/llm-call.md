# LLM Call

LLM Call asks a model once for each item, with no tools and no memory. Use it for one-step jobs: summarise an alert, classify a ticket, draft a message, or pull fields out of text as JSON.

Providers, keys, prices and limits are described in [AI in Flows](../FLOWS-AI.md).

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Model Credential (`credential`) | Required. An AI provider Credential. | none |
| Model (`model`) | Required. The provider's model name. | `claude-sonnet-5-5` |
| Effort (`effort`) | For Claude models: `low` to `max`. Empty is the model's default. | empty |
| Max reply tokens (`maxTokens`) | 1 to 128,000. | 16,000 |
| Temperature (`temperature`) | 0 to 2, for providers that take one. Never sent to Claude models. | empty |
| Web Search (`webSearch`) | Lets the model search the web with its provider's own search; see [Web Search](../FLOWS-AI.md#web-search). | off |
| Searches per reply (`webSearches`) | With Web Search: the most searches in one reply, 1 to 50, for Anthropic and OpenAI. | 5 |
| Search only these domains (`searchDomains`) | With Web Search: such as `example.com`. Gemini takes none. | all |
| Never search these domains (`blockDomains`) | With Web Search, for Anthropic and xAI. Use one of the two lists. | none |
| System prompt (`system`) | How the model should behave. | empty |
| Prompt (`prompt`) | Required. The message for the model. | `{{ $json.chatInput }}` |
| Reply as (`output`) | `text`, or `json`: a reply that matches **JSON schema**. | `text` |
| JSON schema (`schema`) | With `json`: the reply's shape, as a JSON schema object. | none |

## Input and Output

- **Inputs:** `main`, one call per item.
- **Outputs:** `main`, one item per input item: `text` (the reply), `json` (with `json`, the parsed reply), `model`, `stopReason`, `usage` (`inputTokens`, `outputTokens`) and, with Web Search, `sources` (the pages the reply cites, as `{title, url}`).

A reply that is not valid JSON, when JSON was asked for, fails the node. So does a refusal.

## Example

Reply as `json`, with the schema:

```json
{"type": "object", "properties": {"severity": {"type": "string", "enum": ["low", "high"]}, "summary": {"type": "string"}}, "required": ["severity", "summary"]}
```

and the prompt `Classify this alert: {{ $json.message }}` gives an item such as `{"text": "{…}", "json": {"severity": "high", "summary": "Disk almost full on db-2"}, …}`.

[Flow Nodes](README.md)
