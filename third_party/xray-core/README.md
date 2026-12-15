# Patched Xray-core overlay

These files are overlaid on top of the upstream `github.com/xtls/xray-core`
module pinned in the repository's `go.mod` by `go run ./tools/build_xray`.
Only `.go` files are copied; everything else (README, docs) stays here.

What the overlay adds:

- `common/speedlimit/speedlimit.go`: token-bucket shapers (bytes/s) keyed by
  client email and inbound tag, built from the top-level JSON section
  `rateLimits` (`users` / `inbounds` maps with `upMbps` / `downMbps`).
- `infra/conf/xray.go`: parses that section and installs it during config build.
- `app/dispatcher/speedlimit.go`: throttled reader/writer wrappers. `default.go`
  applies them in `getLink` (uplink on `inboundLink.Writer`, downlink on
  `outboundLink.Writer`) and `WrapLink` (`link.Reader` uplink, `link.Writer`
  downlink), and forces `CanSpliceCopy = 3` whenever a limit is active so the
  raw splice-copy fast path cannot bypass the shapers.
- Effective limit for a connection is the stricter of the client limit and the
  inbound limit per direction; a limit of 0 means unlimited. All connections of
  the same user on the same inbound share one bucket per direction.

When updating the `github.com/xtls/xray-core` pin in `go.mod`, re-check that
`infra/conf/xray.go`, `app/dispatcher/default.go`, and the dispatcher/link
interfaces still match before regenerating the overlay files.
