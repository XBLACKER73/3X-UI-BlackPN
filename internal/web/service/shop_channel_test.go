package service

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
)

// The stored channel is taken in every shape an admin copies from Telegram and
// reduced to what getChatMember accepts; a typo is refused instead of stored.
func TestNormalizeShopChannelID(t *testing.T) {
	cases := []struct {
		raw   string
		want  string
		valid bool
	}{
		{"", "", true},
		{"@mychannel", "@mychannel", true},
		{"mychannel", "@mychannel", true},
		{"https://t.me/mychannel", "@mychannel", true},
		{"http://t.me/mychannel/", "@mychannel", true},
		{"https://t.me/mychannel?start=1", "@mychannel", true},
		{"  @my_channel2  ", "@my_channel2", true},
		{"-1001234567890", "-1001234567890", true},
		{"1001234567890", "1001234567890", true},
		{"my channel", "", false},
		{"@my-channel", "", false},
		{"https://t.me/", "", false},
		{"-100abc", "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeShopChannelID(tc.raw)
		if ok != tc.valid || got != tc.want {
			t.Errorf("normalize(%q) = %q, %v; want %q, %v", tc.raw, got, ok, tc.want, tc.valid)
		}
	}
}

// The gate is refused without a channel, and a link longer than the bound is
// refused too; a valid gate round-trips and a switched-off one stores quietly.
func TestChannelGateSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1", CardHolder: "S", InboundIds: []int{1}}

	empty := base
	empty.ChannelGateEnable = true
	if err := svc.SaveSettings(empty); !errors.Is(err, ErrShopChannelGate) {
		t.Fatalf("gate with no channel err = %v, want ErrShopChannelGate", err)
	}

	typo := base
	typo.ChannelGateEnable = true
	typo.ChannelGateID = "@my channel"
	if err := svc.SaveSettings(typo); !errors.Is(err, ErrShopChannelGate) {
		t.Fatalf("gate with a broken channel err = %v, want ErrShopChannelGate", err)
	}

	long := base
	long.ChannelGateEnable = true
	long.ChannelGateID = "@mychannel"
	long.ChannelGateLink = "https://t.me/" + string(make([]byte, shopMaxChannelLinkLen))
	if err := svc.SaveSettings(long); !errors.Is(err, ErrShopChannelGate) {
		t.Fatalf("gate with a long link err = %v, want ErrShopChannelGate", err)
	}

	// A t.me address is normalised, so the bot calls the same member everywhere.
	good := base
	good.ChannelGateEnable = true
	good.ChannelGateID = "https://t.me/mychannel"
	good.ChannelGateLink = "https://t.me/+invite"
	if err := svc.SaveSettings(good); err != nil {
		t.Fatalf("save a valid gate: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if !cfg.ChannelGateEnable || cfg.ChannelGateID != "@mychannel" ||
		cfg.ChannelGateLink != "https://t.me/+invite" {
		t.Fatalf("stored gate = %v %q %q; want the normalised username",
			cfg.ChannelGateEnable, cfg.ChannelGateID, cfg.ChannelGateLink)
	}

	// Switching the gate off keeps its channel for the next time it is turned on.
	off := cfg.ShopSettings
	off.ChannelGateEnable = false
	if err := svc.SaveSettings(off); err != nil {
		t.Fatalf("turn the gate off: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.ChannelGateEnable || cfg.ChannelGateID != "@mychannel" {
		t.Fatalf("stored gate = %v %q; want it off but remembered", cfg.ChannelGateEnable, cfg.ChannelGateID)
	}
}
