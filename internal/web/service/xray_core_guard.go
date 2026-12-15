package service

import "errors"

// xrayCorePatched marks builds that ship the patched xray-core from
// third_party/xray-core (top-level "rateLimits" section). Upstream Xray
// releases do not understand rateLimits and do not enforce it, so the in-panel
// installer must not replace the binary with one downloaded from XTLS/Xray-core.
const xrayCorePatched = true

// errXrayCorePatchedUpdate is returned when the panel's upstream Xray installer
// is invoked on a build that requires the patched core.
var errXrayCorePatchedUpdate = errors.New("this panel uses a patched Xray-core with enforced speed limits; update it through a new 3X-UI-BlackPN release instead of the built-in upstream updater")

// allowUpstreamXrayUpdate lets installer tests exercise the download/swap path
// that production builds intentionally keep disabled.
var allowUpstreamXrayUpdate = false
