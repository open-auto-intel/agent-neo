# MCP Server

Expose Neo's skills to external AI clients via Model Context Protocol.

## Endpoints

| Method | Path | What |
|--------|------|------|
| GET | /mcp/tools | List all skills as MCP tools |
| POST | /mcp/tools/{name} | Invoke a skill |
| GET | /mcp/resources | List MCP resources |
| GET | /mcp/status | MCP server health |

Any MCP-compatible client can connect and drive Neo's 25 builtin skills.
