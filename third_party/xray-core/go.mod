// This file marks the overlay directory as a separate module so the panel's
// own `go build ./...`, `go test ./...` and linters ignore the partial
// xray-core sources. tools/build_xray copies only the .go files into a copy
// of the upstream xray-core module pinned in the root go.mod.
module github.com/xtls/xray-core

go 1.27
