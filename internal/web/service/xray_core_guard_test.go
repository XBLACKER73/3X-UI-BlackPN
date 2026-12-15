package service

import (
	"errors"
	"testing"
)

// This fork ships a patched xray-core that enforces the top-level rateLimits
// section. Upstream releases do not, so the in-panel installer must refuse to
// list, download, or install them over the patched binary.
func TestUpstreamXrayInstallerRefusesPatchedBuild(t *testing.T) {
	if !xrayCorePatched {
		t.Fatal("xrayCorePatched must stay true; the release pipeline builds third_party/xray-core")
	}
	svc := &ServerService{}
	if versions, err := svc.GetXrayVersions(); !errors.Is(err, errXrayCorePatchedUpdate) || versions != nil {
		t.Fatalf("GetXrayVersions() = (%v, %v), want (nil, errXrayCorePatchedUpdate)", versions, err)
	}
	if err := svc.UpdateXray("v26.7.1"); !errors.Is(err, errXrayCorePatchedUpdate) {
		t.Fatalf("UpdateXray() = %v, want errXrayCorePatchedUpdate", err)
	}
	if path, err := svc.downloadXRay("v26.7.1"); !errors.Is(err, errXrayCorePatchedUpdate) || path != "" {
		t.Fatalf("downloadXRay() = (%q, %v), want (\"\", errXrayCorePatchedUpdate)", path, err)
	}
}
