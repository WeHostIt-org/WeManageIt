# AI in Flows

Graph Flows can use language models: the [AI Agent](flow-nodes/ai-agent.md) node runs a model with tools and memory, [LLM Call](flow-nodes/llm-call.md) asks a model once per item, [Generate Image](flow-nodes/generate-image.md) makes pictures, [MCP Client](flow-nodes/mcp-client.md) gives an agent an MCP server's tools, and the [Chat](flow-nodes/chat-trigger.md) trigger serves a chat page and an embeddable widget. The RAG nodes search your own documents in workspace vector stores, as an agent's retriever too: see [Retrieval in Flows](FLOWS-RAG.md). You bring your own provider key; Core counts every call against the workspace's monthly limits. Every call also follows the [AI policy](AI.md): the kill switch, cloud use per provider, the Use AI right and model allow-lists.

## Providers

Each provider is a Credential type (see [Credentials](CREDENTIALS.md#credential-types)). The key is added at egress, so it never reaches items, expressions, logs or errors.

| Provider | Credential type | Default address | Key sent as |
|---|---|---|---|
| Anthropic | `ai_anthropic` | `https://api.anthropic.com` | `X-Api-Key` |
| OpenAI | `ai_openai` | `https://api.openai.com/v1` | `Authorization: Bearer` |
| xAI Grok | `ai_xai` | `https://api.x.ai/v1` | `Authorization: Bearer` |
| DeepSeek | `ai_deepseek` | `https://api.deepseek.com` | `Authorization: Bearer` |
| Mistral | `ai_mistral` | `https://api.mistral.ai/v1` | `Authorization: Bearer` |
| Google Gemini | `ai_gemini` | `https://generativelanguage.googleapis.com/v1beta` | `X-Goog-Api-Key` |
| Ollama | `ai_ollama` | `http://localhost:11434/v1` | none, or `Authorization: Bearer` |
| Voyage AI (embeddings only) | `ai_voyage` | `https://api.voyageai.com/v1` | `Authorization: Bearer` |
| OpenAI-compatible | `ai_openai_compatible` | required: the endpoint, such as OpenRouter, Groq, Together, LM Studio or vLLM | `Authorization: Bearer`, when a key is set |

Every type has an API key (optional for Ollama and OpenAI-compatible endpoints), an optional base URL, and Allowed hosts, which default to the provider's host. Ollama and other endpoints on private networks need an instance administrator to save the Credential, as for any Credential that reaches a private address.

Three adapters speak to them: Anthropic's Messages API (through the official Go SDK, which never sees the key and never reads one from Core's environment), OpenAI's Chat Completions (OpenAI, xAI, DeepSeek, Mistral, Ollama and compatible endpoints), and Gemini's `generateContent`. Each supports tools, JSON output and streaming. Rate limits and provider outages are retried.

### Claude Models

`claude-sonnet-5-5` is the default and suits most agents; `claude-opus-5-5` suits hard reasoning and `claude-haiku-5-5` cheap classification. Claude models think adaptively, and **Effort** sets how much. Requests to Claude never send a temperature. Tool definitions and the system prompt are cached between an agent's rounds, and cache reads show in usage.

## Web Search

**Web Search** on an LLM Call or AI Agent lets the model use its provider's own search. The provider runs the searches; Core sends no request to the pages itself. What the model says from the web comes with its **sources**, the title and address of each page it cites: show them wherever you show the reply.

| Provider | Searches with | Settings |
|---|---|---|
| Anthropic | The web search tool of the Messages API | Searches per reply; domains to search, or to leave out |
| OpenAI | The Responses API, used for these requests only, with nothing stored at OpenAI | Tool calls per reply; domains to search |
| xAI Grok | The Responses API | Domains to search, or to leave out |
| Google Gemini | Google Search; together with other tools it needs a Gemini 3 or newer model | None |

Other providers have no search Core can use, and the node says so. A setting a provider does not take fails the node rather than being dropped. What the model reads on the web can be wrong or written to mislead it: keep **Require approval** on tools that change things.

Providers charge for searches as well as tokens. Core adds Anthropic's ($10 per 1,000) and Gemini's ($14 per 1,000) to the cost; calls that searched with OpenAI or xAI count without a cost.

## Usage Limits

Every model call of an AI node is counted for its workspace, provider, model and Flow, by calendar month (UTC): calls, input, output and cache tokens, and the cost where the model has a price.

Each workspace can have, per provider, a monthly **spending cap** in dollars and a **token budget**; either may be empty. Two limits can apply:

- the **instance's** limit for the workspace, set by instance administrators;
- the workspace's **own** limit, set by its Admins, which applies only where it is lower.

Calls stop at whichever is lower. An AI Agent can also have a **token budget per run**, which stops one item's tool loop sooner; see [Token Budget](#json-replies-and-token-budgets). Before each call Core checks this month's use; a call over a limit fails its node with a message naming the limit, and the run takes its normal error path. Alerters hear once when a provider passes 80% of a limit and again at 100% (alert type `ai_usage`). Setting a limit is audited as `ai.limits.update`.

### Prices

Claude models' list prices are built in. Instance administrators can price any model, which overrides a built-in price, and reset a price to the built-in one; the old custom price is archived. Calls of a model with no price count tokens but no cost, so only the token budget limits them. Changing a price is audited as `ai.prices.update`.

#### Prices From a List

Instance administrators can turn on **Update Prices Automatically** under **Prices**. Once a day Core then downloads a public price list and prices the models of Anthropic, OpenAI, xAI, DeepSeek, Mistral, Google Gemini and Voyage AI from it. It is off until someone turns it on, because it asks an outside service; the request carries nothing about the instance.

- The list is [LiteLLM's](https://github.com/BerriAI/litellm/blob/main/model_prices_and_context_window.json). **Price list** takes the https address of a copy in the same format, for example an internal mirror; a private host must also be allowed in **Settings → Flows**, like any private address a Flow calls.
- A price you set yourself always wins, then the list's, then the built-in one. **Use Standard Price** or **Remove Price** goes back to the list's or built-in price.
- The table shows each price's **Source** and when it was last **Updated**. **Update Now** fetches at once.
- A new price counts from the next call. Costs already counted do not change.
- When the list cannot be read, the earlier prices stay, the page says why, and Core tries again within the hour. A model that leaves the list keeps its last price, and so do all of them when you turn updates off.
- Models of Ollama and OpenAI-compatible servers are not priced from the list, since the same model costs something else there. Price those yourself. A listed price of $0 is not used, so a call never looks free by mistake.

#### The Cost of One Request

An AI Agent's or LLM Call's **Output** shows what its requests used and cost, in the Builder and in a run's timeline, and each reply of the [AI Assistant](AI.md) shows its tokens and cost. A model without a price shows tokens only.

### The AI Usage Page

**Artificial Intelligence → Usage** opens the **AI Usage** page (it was under Automation; old links still open it) for the workspace chosen in the sidebar. Pick a **Month** to see each provider's spend and tokens against its limits (**Limit reached** once a limit is used up), and the **By Model** and **By Flow** tables. The page updates as calls are made.

| Who | Can |
|---|---|
| Every member of the workspace | See its usage and limits. |
| The workspace's Admins | Also **Set Limits** for the workspace's own limit. |
| Instance administrators | Also set the instance's limit for the workspace (the **Limit** choice in **Set Limits**), and see **Prices**, where **Price a Model** and each price's edit button set custom prices. |

## Build with AI

**Build with AI** in the Builder's bar opens a side panel where you describe a Flow in words and get a proposed graph to review. It uses one of the workspace's model Credentials (any provider above) and counts against the same usage limits as AI nodes. The Credential and model you pick are remembered per workspace in your browser; the default model is `claude-opus-5-5`, with high effort on Claude models. For other providers, name the model. To make a Flow in a conversation that keeps its own draft and test runs, use an [AI Session](AI-SESSIONS.md).

- **Create** proposes a whole new graph; accepting it replaces the Builder's graph. **Change** proposes changes to the graph in the Builder. Describe what you want in up to 8,000 characters and choose **Build**.
- The model's plan streams into the panel while it works. It reads a short index of every node type, installed plugins' nodes included, and reads a type's full parameters before using it.
- Every proposal is checked as Save checks it. When the check finds problems the model gets them back, with up to three tries in all; problems that remain are listed with the proposal.
- The proposal shows on the canvas: added nodes outlined green, changed nodes amber, removed nodes struck through in red. The panel lists each change, the problems, and the tokens and cost.
- **Accept** applies the proposal as one change you can undo; a new Flow is tidied. **Discard** drops it. **Refine** asks for changes to the proposal, with the conversation so far. Nothing is saved until you save the Flow, and that version's note reads "Built with AI:" and the proposal's summary.
- The model sees the Credentials you may use, by name and type, never their values, and a proposal keeps a Credential only when you may use it and it fits the node's slot. Existing nodes keep their positions, and pinned data, groups and notes are kept.

### Fix with AI

When a node failed in the run the Builder shows, its details offer **Fix with AI** (not for nodes that only have Save problems). You can add a note on what you want; it sends the node, its type's description, the error and, unless you untick it, up to three of the node's input items (at most 8 KB), and shows the parameters, credentials or settings the model would change, old against new. **Apply** changes the node as one step you can undo. Only that node changes, whatever the model returns.

### Who Can Use It

Workspace Developers and Admins, on Flows they may edit; the Build with AI button is hidden from people who can only run or view the Flow. Each build is audited as `ai.build` with the mode, provider, model, tokens, cost and outcome, never the prompt or the graph.

## Conversations

An AI Agent with memory keeps each session's exchanges in `flow_ai_messages`, encrypted with Core's vault, in a neutral form without any provider's thinking. Conversations stay while the Flow exists. The agent's **Conversations** section in Node Details lists its sessions with their turns and last message time (not their content) to anyone who can read the Flow. **Clear Conversation** and **Clear All Conversations**, shown to people who can edit the Flow (the API also accepts people who can run it), archive them; they are never deleted. An agent can also forget sessions idle for a number of days.

## Security

- Keys are added at egress only. Prompts, tool inputs and results are kept with the run's other data, and Credential values never reach a prompt.
- The model can call only the tools connected to its agent, and every tool acts as the run's owner. WeManageIt nodes that make changes always ask for an approval.
- Tool and MCP results go back to the model as data. A tool result is cut to the agent's limit, 64 KiB by default.
- Public chats need their token, accept only their allowed origins, are rate-limited per route, address and session, and show tool names but never tool inputs, outputs or errors.
- A call the [AI policy](AI.md#flows) refuses fails its node with a message that names the policy, for example the kill switch or cloud use.
- Each node run writes one `ai.call` audit entry with the provider, model, tokens and cost, never the content.

## API

| Method | Path | Does |
|---|---|---|
| `GET` | `/api/flows/ai/usage?workspaceId=&month=` | A workspace's usage, limits and use by Flow. |
| `PUT` | `/api/flows/ai/limits` | Sets a provider's monthly limit, `scope` `instance` or `workspace`. |
| `GET` | `/api/flows/ai/prices` | Model prices and where each came from. |
| `PUT` | `/api/flows/ai/prices` | Prices a model, or resets it. |
| `GET`, `PUT` | `/api/flows/ai/prices/source` | Whether prices are fetched daily, from where, and how the last fetch went. |
| `POST` | `/api/flows/ai/prices/fetch` | Updates prices now. |
| `GET` | `/api/flows/{id}/ai-sessions` | The conversations a Flow's agents remember. |
| `POST` | `/api/flows/{id}/ai-sessions/clear` | Archives a conversation, or all of an agent's. |
| `POST` | `/api/flows/ai/build` | Build with AI: streams the plan and a checked proposal (server-sent events `text`, `check`, `proposal` and `error`). |
| `GET` | `/api/flows/{id}/nodes/{node}/chat` | A Chat node's chat. |
| `POST` | `/api/flows/{id}/nodes/{node}/chat-token` | Makes or rotates a public chat's token, shown once; needs edit access to the Flow. |

Evaluations, which test a Flow or an AI node against cases, have their own page: [Flow Evaluations](FLOW-EVALUATIONS.md). The chat's own addresses are on [the Chat node's page](flow-nodes/chat-trigger.md#addresses).

## JSON Replies and Token Budgets

**AI Agent** can reply as JSON of a schema, as LLM Call can, after any tool calls. It works on every provider:

| Provider | `auto` asks with |
|---|---|
| Anthropic, OpenAI, xAI, Mistral, Gemini | The provider's structured output (`native`). |
| DeepSeek, Ollama, OpenAI-compatible | A `final_answer` tool whose input is the reply (`tool`). |
| Any provider that turns the schema down | `tool`, from that call on. |

A **prompt** mode puts the schema in the system prompt instead, for models with neither structured output nor tools. Core checks every reply against the schema and asks once more when it does not fit; the second miss fails the node. The reply is in the item's `json`.

An agent's **Input token budget** and **Output token budget** cap one item's run over every round of its tool loop. Core checks them before each call and caps each reply at what is left of the output budget. A run that uses its budget stops with an error naming what it used, or goes to the node's error output with its usage when the node has one. Every call still counts toward the workspace's monthly limits above. Details are in [AI Agent](flow-nodes/ai-agent.md#json-replies).

## Answering From Your Documents

To let an agent answer from your own documents, connect [Vector Store Query](flow-nodes/vector-store-query.md) to its Tools handle: it becomes the agent's retriever. Loading the documents into a vector store, and the embedding providers, are described in [Retrieval in Flows](FLOWS-RAG.md).

## Not Included Yet

- Files in chat messages. (To try a chat in the Builder, use [Test Chat](FLOWS.md#test-events-and-test-chat).)
- Listing a provider's models when testing a Credential, and a usage chip on runs in Executions.
- Plugin nodes as tools, and MCP servers run as local processes.

[Flows](FLOWS.md)
