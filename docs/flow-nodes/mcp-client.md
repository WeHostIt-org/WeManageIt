# MCP Client

MCP Client gives an [AI Agent](ai-agent.md) the tools of a Model Context Protocol server. Connect it to the agent's **Tools** handle; it has no other connections. The agent opens one session with the server per run, lists its tools, and calls them as the model asks.

## Parameters

| Parameter | What It Does | Default |
|---|---|---|
| Credential (`credential`) | Optional. A Bearer Token, Header Auth, API Key or OAuth2 Credential, added to each request at egress. | none |
| Server (`server`) | `url`: a server's address. `wemanageit`: This WeManageIt, Core's own MCP tools. | `url` |
| Server URL (`url`) | With `url`: the server's Streamable HTTP endpoint, such as `https://mcp.example.com/mcp`. | none |
| Tools (`tools`) | Only these of the server's tools; empty offers them all. A listed tool the server lacks fails the agent. | all |
| Tools to leave out (`excludeTools`) | Never these, also when the server adds tools later. One the server lacks is no error. Use this list or **Tools**, not both. | none |

## Servers

- **A server's address:** Core speaks MCP over Streamable HTTP (protocol `2025-06-18`), and reads JSON and event-stream answers. Requests go through Core's egress: with a Credential, its Allowed hosts apply; without one, private and metadata addresses are refused as for HTTP Request. Servers run as local processes (stdio) are not supported.
- **This WeManageIt:** the agent calls Core's `/api/mcp` in-process as the run's owner, with no API key. Core's MCP endpoint takes administrators only ([MCP](../MCP.md#notes)), but lets a Flow run's own calls through, so the owner need not be an administrator. Every tool call is still checked and audited as the owner, so the agent reaches only what they may. Tools not marked read-only ask for an Approval before each call.

## Tools

To offer different tools in different runs, use the agent's [Tools for this run](ai-agent.md#choosing-tools-per-run).

The model sees each tool by the server's name for it. When two of an agent's tools would share a name, the MCP tool's name is prefixed with the node's name. Each call is recorded as a run of the MCP Client node, with the tool's input and its text and structured result. A result the server marks as an error goes back to the model as one.

[Flow Nodes](README.md)
