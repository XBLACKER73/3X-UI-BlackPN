# tools/brew-mcp

Developer tool. A small MCP client for Brew (https://brew.new/api/mcp), built on
`@modelcontextprotocol/sdk`. It uses `BREW_API_KEY` and Brew MCP tools only.
The panel and the API server do not import it.

## What it does

1. Connects to Brew's remote MCP endpoint and lists the tool schemas.
2. Calls `get_brew_capabilities` to show the connection scope.
3. Calls `list_brands` / `get_brand` and waits until the brand is ready.
4. Calls `create_email` once to save one welcome email draft.
5. Polls `get_email` until generation ends, then prints the Brew review link.

It never calls `send_email`, never publishes and never activates an automation.

## Run

```powershell
# Windows PowerShell
$env:BREW_API_KEY = "brew_your_key"   # Brew: Settings -> API
node tools/brew-mcp/create-welcome-draft.mjs
```

```sh
# Linux / macOS
BREW_API_KEY=brew_your_key node tools/brew-mcp/create-welcome-draft.mjs
```

`npm run welcome-draft` in this folder does the same.

Keep the key in your shell, or in the git-ignored `.env`. Never commit it.

## Optional variables

| Variable | Default | Use |
| --- | --- | --- |
| `BREW_MCP_URL` | `https://brew.new/api/mcp` | Other endpoint |
| `BREW_BRAND_ID` | first brand | Choose a brand on a multi-brand key |
| `BREW_WELCOME_PROMPT` | built-in | Different design prompt |
| `BREW_POLL_TIMEOUT_MS` | `180000` | Wait budget for generation |

## Cost

Each run creates one design and Brew bills it in credits. Polling `get_email`
is free. Run it again only when you want another draft.

## Network

The script uses Node's built-in `fetch`. If this machine reaches the internet
through a local proxy, give Node the proxy too:

```powershell
$env:HTTPS_PROXY = "http://127.0.0.1:10808"
$env:NODE_USE_ENV_PROXY = "1"
```