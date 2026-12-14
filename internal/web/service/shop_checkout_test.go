package service

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
)

// openCheckoutShop opens the shop with the wallet and a minimum deposit, so the
// quick amounts have a floor to respect.
func openCheckoutShop(t *testing.T) *ShopService {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:       true,
		CardNumber:   "1234",
		CardHolder:   "Store",
		InboundIds:   []int{1},
		WalletEnable: true,
		MinTopup:     50_000,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return svc
}

// The note and the help link are bounded, and a link Telegram could not open is
// refused instead of leaving a dead button in the chat.
func TestCheckoutSettingsGuards(t *testing.T) {
	svc := openCheckoutShop(t)
	base, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := base.ShopSettings

	settings.PaymentNote = strings.Repeat("x", 301)
	if err := svc.SaveSettings(settings); !errors.Is(err, ErrShopPaymentNote) {
		t.Fatalf("a 301-character note err = %v, want ErrShopPaymentNote", err)
	}
	settings.PaymentNote = ""

	bareLink := settings
	bareLink.SupportLink = "t.me/help"
	if err := svc.SaveSettings(bareLink); !errors.Is(err, ErrShopSupportLink) {
		t.Fatalf("a bare handle err = %v, want ErrShopSupportLink", err)
	}
	ftpLink := settings
	ftpLink.SupportLink = "ftp://example.com"
	if err := svc.SaveSettings(ftpLink); !errors.Is(err, ErrShopSupportLink) {
		t.Fatalf("an ftp link err = %v, want ErrShopSupportLink", err)
	}
	spacedLink := settings
	spacedLink.SupportLink = "https://t.me/a b"
	if err := svc.SaveSettings(spacedLink); !errors.Is(err, ErrShopSupportLink) {
		t.Fatalf("a link with a space err = %v, want ErrShopSupportLink", err)
	}
	tgLink := settings
	tgLink.SupportLink = "tg://user?id=42"
	if err := svc.SaveSettings(tgLink); err != nil {
		t.Fatalf("a tg link should save: %v", err)
	}
}

// The wallet takes at most five quick amounts, and each must be one it would
// actually accept, so a button never answers with an error.
func TestTopupPresetGuards(t *testing.T) {
	svc := openCheckoutShop(t)
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings

	tooMany := settings
	tooMany.TopupPresets = []int64{50_000, 60_000, 70_000, 80_000, 90_000, 100_000}
	if err := svc.SaveSettings(tooMany); !errors.Is(err, ErrShopTopupPresets) {
		t.Fatalf("six presets err = %v, want ErrShopTopupPresets", err)
	}

	belowMin := settings
	belowMin.TopupPresets = []int64{49_999}
	if err := svc.SaveSettings(belowMin); !errors.Is(err, ErrShopTopupPresets) {
		t.Fatalf("a preset under the minimum err = %v, want ErrShopTopupPresets", err)
	}

	aboveCap := settings
	aboveCap.TopupPresets = []int64{shopMaxTopup + 1}
	if err := svc.SaveSettings(aboveCap); !errors.Is(err, ErrShopTopupPresets) {
		t.Fatalf("a preset over the cap err = %v, want ErrShopTopupPresets", err)
	}

	// Duplicates and a stray zero are normalized rather than refused: the panel
	// tag field makes them easy to type.
	good := settings
	good.TopupPresets = []int64{100_000, 100_000, 0, 250_000}
	if err := svc.SaveSettings(good); err != nil {
		t.Fatalf("save presets: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	want := []int64{100_000, 250_000}
	if len(cfg.TopupPresets) != len(want) {
		t.Fatalf("stored presets = %v; want %v", cfg.TopupPresets, want)
	}
	for index, amount := range want {
		if cfg.TopupPresets[index] != amount {
			t.Fatalf("stored presets = %v; want %v", cfg.TopupPresets, want)
		}
	}
}

// The note, the link and the quick amounts survive a save and a read together.
func TestCheckoutSettingsRoundTrip(t *testing.T) {
	svc := openCheckoutShop(t)
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.PaymentNote = "  Send the exact amount; the bank is open 9 to 17.  "
	settings.SupportLink = "https://t.me/store_help"
	settings.TopupPresets = []int64{50_000, 200_000}
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.PaymentNote != "Send the exact amount; the bank is open 9 to 17." {
		t.Fatalf("note = %q; want it trimmed", cfg.PaymentNote)
	}
	if cfg.SupportLink != "https://t.me/store_help" {
		t.Fatalf("link = %q", cfg.SupportLink)
	}
	if len(cfg.TopupPresets) != 2 || cfg.TopupPresets[0] != 50_000 || cfg.TopupPresets[1] != 200_000 {
		t.Fatalf("presets = %v; want the two saved amounts", cfg.TopupPresets)
	}
}
