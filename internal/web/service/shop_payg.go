package service

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// Pay-as-you-go prices the traffic and days the buyer picks from a base fee and
// per-GB/per-day rates; orders ride the normal shop lifecycle for free.
const (
	// ShopPaygPlanID is the plan id every pay-as-you-go order carries; no fixed
	// plan can have it, because plan ids always contain "gb-<days>d".
	ShopPaygPlanID = "payg"

	// shopMaxPaygPresets bounds the quick packages offered on the PAYG screen.
	shopMaxPaygPresets = 6
	// shopMaxPaygNoteLen keeps the buyer note one readable paragraph.
	shopMaxPaygNoteLen = 300
)

// ShopPaygPreset is one quick package button on the pay-as-you-go screen.
type ShopPaygPreset struct {
	GB   int64 `json:"gb"`
	Days int   `json:"days"`
}

var (
	// ErrShopPaygPrice refuses to switch PAYG on with no price at all.
	ErrShopPaygPrice = errors.New("pay-as-you-go needs a price per GB, a price per day or a base fee above zero")
	// ErrShopPaygAmounts bounds the numeric price settings.
	ErrShopPaygAmounts = errors.New("pay-as-you-go amounts must be whole numbers from 0 up to 1000000000")
	// ErrShopPaygRange refuses a traffic or day range whose bounds do not make
	// sense, or a range past the normal shop limits.
	ErrShopPaygRange = errors.New("the pay-as-you-go range needs a minimum of at least 1 and a maximum at or above it")
	// ErrShopPaygStep refuses a zero or oversized step.
	ErrShopPaygStep = errors.New("the pay-as-you-go step must be from 1 up to its maximum")
	// ErrShopPaygPresets refuses too many presets, or one outside the allowed
	// range, which would look like a broken button to the buyer.
	ErrShopPaygPresets = errors.New("pay-as-you-go takes at most 6 packages inside the traffic and day range")
	// ErrShopPaygNote refuses a buyer note longer than a readable paragraph.
	ErrShopPaygNote = errors.New("the pay-as-you-go note must be at most 300 characters")
	// ErrShopPaygOff refuses a PAYG order while the service is switched off.
	ErrShopPaygOff = errors.New("pay-as-you-go is not available right now")
	// ErrShopPaygSelection refuses traffic or days outside the configured range.
	ErrShopPaygSelection = errors.New("the pay-as-you-go selection is outside the allowed range")
)

// PaygActive reports whether the shop is open and pay-as-you-go can be sold.
func PaygActive(cfg *ShopConfig) bool {
	if cfg == nil || !cfg.Enable || !cfg.PaygEnable {
		return false
	}
	s := &cfg.ShopSettings
	if s.PaygMinGB < 1 || s.PaygMaxGB < s.PaygMinGB || s.PaygMaxGB > shopMaxTrafficGB {
		return false
	}
	if s.PaygMinDays < 1 || s.PaygMaxDays < s.PaygMinDays || s.PaygMaxDays > shopMaxDays {
		return false
	}
	return s.PaygBasePrice > 0 || s.PaygPricePerGB > 0 || s.PaygPricePerDay > 0
}

// PaygPrice computes the buyer's price before any sale or coupon: the base fee
// plus traffic and duration, rounded up to RoundTo when that is above one.
func PaygPrice(settings *ShopSettings, gb int64, days int) int64 {
	if settings == nil || gb <= 0 || days <= 0 {
		return 0
	}
	price := settings.PaygBasePrice +
		gb*settings.PaygPricePerGB +
		int64(days)*settings.PaygPricePerDay
	if price <= 0 {
		return 0
	}
	if round := settings.PaygRoundTo; round > 1 {
		if rem := price % round; rem != 0 {
			price += round - rem
		}
	}
	return price
}

// PaygPlan turns a selection into the pseudo plan the shop already understands,
// validating range and price at order time so a stale keyboard cannot still buy.
func (s *ShopService) PaygPlan(cfg *ShopConfig, gb int64, days int) (ShopPlan, error) {
	if cfg == nil || !cfg.Enable {
		return ShopPlan{}, ErrShopClosed
	}
	if !cfg.PaygEnable {
		return ShopPlan{}, ErrShopPaygOff
	}
	if gb < cfg.PaygMinGB || gb > cfg.PaygMaxGB || gb > shopMaxTrafficGB ||
		days < cfg.PaygMinDays || days > cfg.PaygMaxDays || days > shopMaxDays {
		return ShopPlan{}, ErrShopPaygSelection
	}
	price := PaygPrice(&cfg.ShopSettings, gb, days)
	if price <= 0 {
		return ShopPlan{}, ErrShopPaygPrice
	}
	return ShopPlan{
		Id:        ShopPaygPlanID,
		TrafficGB: gb,
		Days:      days,
		Price:     price,
		PerBuyer:  cfg.PaygPerBuyer,
		Note:      cfg.PaygNote,
	}, nil
}

// CreatePaygOrder creates a receipt-waiting PAYG order priced from the current
// settings. The caller supplies the buyer's discount code, if any.
func (s *ShopService) CreatePaygOrder(tgUserID, gb int64, days int) (*model.ShopOrder, error) {
	return s.CreatePaygOrderWithDiscount(tgUserID, gb, days, "")
}

// CreatePaygOrderWithDiscount is CreatePaygOrder with a coupon code.
func (s *ShopService) CreatePaygOrderWithDiscount(tgUserID, gb int64, days int, code string) (*model.ShopOrder, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	plan, err := s.PaygPlan(cfg, gb, days)
	if err != nil {
		return nil, err
	}
	return s.createOrder(tgUserID, plan, cfg.InboundIds, code, "")
}

// PayPaygFromWallet pays a PAYG order from the buyer's balance.
func (s *ShopService) PayPaygFromWallet(tgUserID, gb int64, days int) (*model.ShopOrder, error) {
	return s.PayPaygFromWalletWithDiscount(tgUserID, gb, days, "")
}

// PayPaygFromWalletWithDiscount is PayPaygFromWallet with a coupon code.
func (s *ShopService) PayPaygFromWalletWithDiscount(tgUserID, gb int64, days int, code string) (*model.ShopOrder, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	plan, err := s.PaygPlan(cfg, gb, days)
	if err != nil {
		return nil, err
	}
	return s.payOrderFromWallet(tgUserID, plan, cfg.InboundIds, code, "")
}

// normalizeShopPaygPresets trims the presets to unique positive pairs, keeping
// the owner's order so the buttons stay where they were saved.
func normalizeShopPaygPresets(in []ShopPaygPreset) []ShopPaygPreset {
	out := make([]ShopPaygPreset, 0, len(in))
	seen := make(map[ShopPaygPreset]bool, len(in))
	for _, preset := range in {
		if preset.GB <= 0 || preset.Days <= 0 || seen[preset] {
			continue
		}
		seen[preset] = true
		out = append(out, preset)
	}
	return out
}

// normalizeShopPaygDefaults repairs a stored row saved before these settings
// existed, so an old shop reads the same defaults the panel shows.
func normalizeShopPaygDefaults(s *ShopSettings) {
	if s.PaygMinGB < 1 {
		s.PaygMinGB = 1
	}
	if s.PaygMaxGB < 1 {
		s.PaygMaxGB = 100
	}
	if s.PaygMaxGB < s.PaygMinGB {
		s.PaygMaxGB = s.PaygMinGB
	}
	if s.PaygGBStep < 1 {
		s.PaygGBStep = 1
	}
	if s.PaygMinDays < 1 {
		s.PaygMinDays = 1
	}
	if s.PaygMaxDays < 1 {
		s.PaygMaxDays = 30
	}
	if s.PaygMaxDays < s.PaygMinDays {
		s.PaygMaxDays = s.PaygMinDays
	}
	if s.PaygDayStep < 1 {
		s.PaygDayStep = 1
	}
}

// validateShopPaygSettings checks the PAYG fields and writes repaired values
// back; zero ranges mean "default" so an old payload without them still saves.
func validateShopPaygSettings(settings *ShopSettings) ([]ShopPaygPreset, error) {
	if settings.PaygBasePrice < 0 || settings.PaygBasePrice > shopMaxReward ||
		settings.PaygPricePerGB < 0 || settings.PaygPricePerGB > shopMaxReward ||
		settings.PaygPricePerDay < 0 || settings.PaygPricePerDay > shopMaxReward ||
		settings.PaygRoundTo < 0 || settings.PaygRoundTo > shopMaxReward {
		return nil, ErrShopPaygAmounts
	}
	if settings.PaygPerBuyer < 0 || settings.PaygPerBuyer > shopMaxPerBuyer {
		return nil, ErrShopPlanPerBuyer
	}
	if settings.PaygMinGB == 0 {
		settings.PaygMinGB = 1
	}
	if settings.PaygMaxGB == 0 {
		settings.PaygMaxGB = 100
	}
	if settings.PaygGBStep == 0 {
		settings.PaygGBStep = 1
	}
	if settings.PaygMinDays == 0 {
		settings.PaygMinDays = 1
	}
	if settings.PaygMaxDays == 0 {
		settings.PaygMaxDays = 30
	}
	if settings.PaygDayStep == 0 {
		settings.PaygDayStep = 1
	}
	if settings.PaygMinGB < 1 || settings.PaygMaxGB > shopMaxTrafficGB ||
		settings.PaygMaxGB < settings.PaygMinGB {
		return nil, ErrShopPaygRange
	}
	if settings.PaygGBStep < 1 || settings.PaygGBStep > settings.PaygMaxGB {
		return nil, ErrShopPaygStep
	}
	if settings.PaygMinDays < 1 || settings.PaygMaxDays > shopMaxDays ||
		settings.PaygMaxDays < settings.PaygMinDays {
		return nil, ErrShopPaygRange
	}
	if settings.PaygDayStep < 1 || settings.PaygDayStep > settings.PaygMaxDays {
		return nil, ErrShopPaygStep
	}
	settings.PaygNote = strings.TrimSpace(settings.PaygNote)
	if len([]rune(settings.PaygNote)) > shopMaxPaygNoteLen {
		return nil, ErrShopPaygNote
	}
	presets := normalizeShopPaygPresets(settings.PaygPresets)
	if len(presets) > shopMaxPaygPresets {
		return nil, ErrShopPaygPresets
	}
	for _, preset := range presets {
		if preset.GB > shopMaxTrafficGB || preset.Days > shopMaxDays {
			return nil, ErrShopPaygPresets
		}
		if settings.PaygEnable && (preset.GB < settings.PaygMinGB || preset.GB > settings.PaygMaxGB ||
			preset.Days < settings.PaygMinDays || preset.Days > settings.PaygMaxDays) {
			return nil, ErrShopPaygPresets
		}
	}
	if settings.PaygEnable && settings.PaygBasePrice <= 0 &&
		settings.PaygPricePerGB <= 0 && settings.PaygPricePerDay <= 0 {
		return nil, ErrShopPaygPrice
	}
	settings.PaygPresets = presets
	return presets, nil
}

// decodeShopPaygPresets reads the stored JSON list and never fails: a corrupted
// row behaves like no presets, so the buyer still gets the stepper and input.
func decodeShopPaygPresets(raw string) []ShopPaygPreset {
	out := []ShopPaygPreset{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []ShopPaygPreset{}
	}
	return out
}
