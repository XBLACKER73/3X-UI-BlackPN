package model

import "testing"

func TestEffectiveSpeedLimits(t *testing.T) {
	cases := []struct {
		name             string
		legacy, up, down int
		wantUp, wantDown int
	}{
		{name: "all zero is unlimited", legacy: 0, up: 0, down: 0, wantUp: 0, wantDown: 0},
		{name: "legacy applies to both directions", legacy: 20, up: 0, down: 0, wantUp: 20, wantDown: 20},
		{name: "separate caps override legacy", legacy: 20, up: 5, down: 15, wantUp: 5, wantDown: 15},
		{name: "only upload cap leaves download unlimited", legacy: 0, up: 5, down: 0, wantUp: 5, wantDown: 0},
		{name: "only download cap leaves upload unlimited", legacy: 20, up: 0, down: 7, wantUp: 0, wantDown: 7},
		{name: "negative caps are clamped to unlimited", legacy: 0, up: -3, down: -4, wantUp: 0, wantDown: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			up, down := EffectiveSpeedLimits(tc.legacy, tc.up, tc.down)
			if up != tc.wantUp || down != tc.wantDown {
				t.Fatalf("EffectiveSpeedLimits(%d, %d, %d) = (%d, %d), want (%d, %d)",
					tc.legacy, tc.up, tc.down, up, down, tc.wantUp, tc.wantDown)
			}
		})
	}
}

func TestNormalizeSpeedLimits(t *testing.T) {
	cases := []struct {
		name                         string
		legacy, up, down             int
		wantLegacy, wantUp, wantDown int
	}{
		{name: "legacy only is kept", legacy: 20, up: 0, down: 0, wantLegacy: 20, wantUp: 0, wantDown: 0},
		{name: "separate cap clears legacy", legacy: 20, up: 5, down: 0, wantLegacy: 0, wantUp: 5, wantDown: 0},
		{name: "both separate caps clear legacy", legacy: 20, up: 5, down: 8, wantLegacy: 0, wantUp: 5, wantDown: 8},
		{name: "zeroing separate caps removes every limit", legacy: 0, up: 0, down: 0, wantLegacy: 0, wantUp: 0, wantDown: 0},
		{name: "negatives are clamped", legacy: -1, up: -2, down: -3, wantLegacy: 0, wantUp: 0, wantDown: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			legacy, up, down := NormalizeSpeedLimits(tc.legacy, tc.up, tc.down)
			if legacy != tc.wantLegacy || up != tc.wantUp || down != tc.wantDown {
				t.Fatalf("NormalizeSpeedLimits(%d, %d, %d) = (%d, %d, %d), want (%d, %d, %d)",
					tc.legacy, tc.up, tc.down, legacy, up, down, tc.wantLegacy, tc.wantUp, tc.wantDown)
			}
		})
	}
}

func TestClientRecordPreservesSeparateSpeedLimits(t *testing.T) {
	client := Client{Email: "speed@example.test", SpeedLimitUpMbps: 4, SpeedLimitDownMbps: 12}
	rec := client.ToRecord()
	if rec.SpeedLimitUpMbps != 4 || rec.SpeedLimitDownMbps != 12 {
		t.Fatalf("ToRecord lost speed limits: up=%d down=%d", rec.SpeedLimitUpMbps, rec.SpeedLimitDownMbps)
	}
	back := rec.ToClient()
	if back.SpeedLimitUpMbps != 4 || back.SpeedLimitDownMbps != 12 {
		t.Fatalf("ToClient lost speed limits: up=%d down=%d", back.SpeedLimitUpMbps, back.SpeedLimitDownMbps)
	}
}
