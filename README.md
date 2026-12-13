# 3X-UI BlackPN

Fork of [3X-UI](https://github.com/MHSanaei/3x-ui) with a config shop in the Telegram bot.
The fork's panel version is **3.12.7**, based on upstream **3.12.0**.

## Features

- **Multi-protocol inbounds** — VLESS, VMess, Trojan, Shadowsocks, WireGuard, AmneziaWG, TUIC v5, Hysteria2, MTProto, HTTP, SOCKS (Mixed), Tunnel, and TUN.
- **Transports and security** — TCP (Raw), mKCP, WebSocket, gRPC, HTTPUpgrade, and XHTTP, with TLS, XTLS, and REALITY.
- **AmneziaWG built in** — DPI-resistant WireGuard in a userspace stack; no kernel module.
- **Native TUIC v5 server** — in-process QUIC server with routing and per-client traffic.
- **MTProto proxies** — per-client FakeTLS secrets, ad-tags, and quotas, applied live.
- **Fallbacks** — several protocols on one port (for example VLESS and Trojan on 443).
- **Per-client management** — traffic quota, expiry date, IP limit, HWID limit, renewal, online status, share links, QR codes, and subscriptions.
- **Traffic statistics** — per inbound, per client, and per outbound, with reset.
- **Multi-node support** — manage and scale several servers from one panel, and clone inbounds to other nodes.
- **Outbound and routing** — WARP, NordVPN, PIA, custom rules, load balancers, proxy chaining, and browsable geosite/geoip categories.
- **Subscription server** — raw, JSON, and Clash output, selected by User-Agent, with custom page templates.
- **Telegram and Discord bots** — remote monitoring and management.
- **Telegram config shop** (BlackPN) — a client buys a plan in the bot and an admin only approves the payment; the bot creates the config and sends the links.
- **RESTful API** — scoped tokens with optional expiry, and an in-panel API reference.
- **Installable panel (PWA)** — pin the panel to a desktop or phone home screen.
- **Flexible storage** — SQLite (default) or PostgreSQL.
- **14 UI languages** — with dark and light themes.
- **Fail2ban integration** — enforce per-client IP limits.

## Quick install

Install from this fork:

```bash
bash <(curl -Ls https://raw.githubusercontent.com/XBLACKER73/3X-UI-BlackPN/main/install.sh)
```

Update an existing install from this fork:

```bash
bash <(curl -Ls https://raw.githubusercontent.com/XBLACKER73/3X-UI-BlackPN/main/update.sh)
```

After install, run `x-ui` to open the management menu (start, stop, settings, SSL, logs, update).

The installer is quiet: it shows one line that says what it does now, writes the full output to `/tmp/x-ui-install.log`, and prints the panel URL, username, and password at the end. To see all output, run it with `XUI_QUIET=0`.

## Build from source

```bash
make dist-stub
make build
```

Go 1.27.5 and a C compiler are needed, because the SQLite driver uses cgo.
