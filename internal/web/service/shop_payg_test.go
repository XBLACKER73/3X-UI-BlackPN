package service

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// openPaygShop opens the shop with pay-as-you-go priced and enabled.
func openPaygShop(t *testing.T) *ShopService {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:          true,
		CardNumber:      "1234",
		CardHolder:      "Store",
		InboundIds:      []int{1},
		WalletEnable:    true,
		PaygEnable:      true,
		PaygBasePrice:   10_000,
		PaygPricePerGB:  5_000,
		PaygPricePerDay: 2_000,
		PaygMinGB:       1,
		PaygMaxGB:       100,
		PaygGBStep:      1,
		PaygMinDays:     1,
		PaygMaxDays:     60,
		PaygDayStep:     1,
		PaygPresets:     []ShopPaygPreset{{GB: 10, Days: 30}, {GB: 25, Days: 30}},
		PaygNote:        "Pay only for what you use",
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	return svc
}

// The price is the base fee plus traffic and duration, and rounding only ever
// moves it up to the configured step.
func TestPaygPriceAndRounding(t *testing.T) {
	settings := &ShopSettings{PaygBasePrice: 10_000, PaygPricePerGB: 5_000, PaygPricePerDay: 2_000}
	if got := PaygPrice(settings, 10, 30); got != 120_000 {
		t.Fatalf("price = %d, want 120000", got)
	}
	// Rounding up to the step keeps the charged sum tidy.
	odd := &ShopSettings{PaygBasePrice: 245, PaygPricePerGB: 4_000, PaygPricePerDay: 100, PaygRoundTo: 1_000}
	if got := PaygPrice(odd, 3, 1); got != 13_000 {
		t.Fatalf("rounded price = %d, want 13000", got)
	}
	// An exact multiple must not gain an extra step.
	exact := &ShopSettings{PaygPricePerGB: 1_000, PaygRoundTo: 1_000}
	if got := PaygPrice(exact, 5, 1); got != 5_000 {
		t.Fatalf("exact rounded price = %d, want 5000", got)
	}
	if got := PaygPrice(settings, 0, 30); got != 0 {
		t.Fatalf("zero traffic price = %d, want 0", got)
	}
	if got := PaygPrice(settings, 10, 0); got != 0 {
		t.Fatalf("zero day price = %d, want 0", got)
	}
}

// A switched-on PAYG must have a price and sane ranges, steps and presets, and
// an untouched payload gets the documented defaults.
func TestPaygSettingsGuards(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	base := ShopSettings{Enable: true, CardNumber: "1234", CardHolder: "Store", InboundIds: []int{1}}

	noPrice := base
	noPrice.PaygEnable = true
	if err := svc.SaveSettings(noPrice); !errors.Is(err, ErrShopPaygPrice) {
		t.Fatalf("enabled without a price err = %v, want ErrShopPaygPrice", err)
	}

	negative := base
	negative.PaygPricePerGB = -1
	if err := svc.SaveSettings(negative); !errors.Is(err, ErrShopPaygAmounts) {
		t.Fatalf("negative amount err = %v, want ErrShopPaygAmounts", err)
	}

	backwards := base
	backwards.PaygPricePerGB = 1_000
	backwards.PaygEnable = true
	backwards.PaygMinGB = 10
	backwards.PaygMaxGB = 5
	if err := svc.SaveSettings(backwards); !errors.Is(err, ErrShopPaygRange) {
		t.Fatalf("backwards range err = %v, want ErrShopPaygRange", err)
	}

	bigStep := base
	bigStep.PaygPricePerGB = 1_000
	bigStep.PaygEnable = true
	bigStep.PaygMinGB = 1
	bigStep.PaygMaxGB = 10
	bigStep.PaygGBStep = 11
	if err := svc.SaveSettings(bigStep); !errors.Is(err, ErrShopPaygStep) {
		t.Fatalf("oversized step err = %v, want ErrShopPaygStep", err)
	}

	tooMany := base
	tooMany.PaygPricePerGB = 1_000
	tooMany.PaygEnable = true
	tooMany.PaygMinGB = 1
	tooMany.PaygMaxGB = 100
	tooMany.PaygGBStep = 1
	tooMany.PaygMinDays = 1
	tooMany.PaygMaxDays = 30
	tooMany.PaygDayStep = 1
	tooMany.PaygPresets = make([]ShopPaygPreset, 0, shopMaxPaygPresets+1)
	for i := 0; i <= shopMaxPaygPresets; i++ {
		tooMany.PaygPresets = append(tooMany.PaygPresets, ShopPaygPreset{GB: int64(i + 1), Days: 1})
	}
	if err := svc.SaveSettings(tooMany); !errors.Is(err, ErrShopPaygPresets) {
		t.Fatalf("too many presets err = %v, want ErrShopPaygPresets", err)
	}

	outside := tooMany
	outside.PaygPresets = []ShopPaygPreset{{GB: 101, Days: 1}}
	if err := svc.SaveSettings(outside); !errors.Is(err, ErrShopPaygPresets) {
		t.Fatalf("out-of-range preset err = %v, want ErrShopPaygPresets", err)
	}

	longNote := base
	longNote.PaygPricePerGB = 1_000
	longNote.PaygNote = strings.Repeat("x", shopMaxPaygNoteLen+1)
	if err := svc.SaveSettings(longNote); !errors.Is(err, ErrShopPaygNote) {
		t.Fatalf("long note err = %v, want ErrShopPaygNote", err)
	}

	// Zero ranges on an old payload fall back to the documented defaults.
	plain := base
	plain.PaygPricePerGB = 1_000
	if err := svc.SaveSettings(plain); err != nil {
		t.Fatalf("save with default ranges: %v", err)
	}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.PaygMinGB != 1 || cfg.PaygMaxGB != 100 || cfg.PaygGBStep != 1 ||
		cfg.PaygMinDays != 1 || cfg.PaygMaxDays != 30 || cfg.PaygDayStep != 1 {
		t.Fatalf("defaults = %+v, want 1..100 per 1 GB and 1..30 per 1 day", cfg.ShopSettings)
	}
}

// Pay-as-you-go settings survive a save and read, duplicates and zeros in the
// preset list are cleaned, and switching the service off keeps the values.
func TestPaygSettingsRoundTrip(t *testing.T) {
	svc := openPaygShop(t)
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.PaygPresets = []ShopPaygPreset{{GB: 5, Days: 7}, {GB: 5, Days: 7}, {GB: 0, Days: 3}, {GB: 20, Days: 30}}
	settings.PaygNote = "  Flexible plan  "
	settings.PaygRoundTo = 5_000
	settings.PaygPerBuyer = 3
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if len(cfg.PaygPresets) != 2 || cfg.PaygPresets[0] != (ShopPaygPreset{GB: 5, Days: 7}) ||
		cfg.PaygPresets[1] != (ShopPaygPreset{GB: 20, Days: 30}) {
		t.Fatalf("presets = %#v, want 5/7 then 20/30", cfg.PaygPresets)
	}
	if cfg.PaygNote != "Flexible plan" || cfg.PaygRoundTo != 5_000 || cfg.PaygPerBuyer != 3 ||
		cfg.PaygBasePrice != 10_000 || cfg.PaygPricePerGB != 5_000 || cfg.PaygPricePerDay != 2_000 {
		t.Fatalf("settings = %+v, want the saved values", cfg.ShopSettings)
	}

	// Switching off hides the service but keeps every number.
	off := cfg.ShopSettings
	off.PaygEnable = false
	if err := svc.SaveSettings(off); err != nil {
		t.Fatalf("turn payg off: %v", err)
	}
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config after off: %v", err)
	}
	if cfg.PaygEnable || cfg.PaygPricePerGB != 5_000 || len(cfg.PaygPresets) != 2 || PaygActive(cfg) {
		t.Fatalf("switched-off payg = %+v, want values kept and inactive", cfg.ShopSettings)
	}
}

// A selection outside the owner's range is refused at the moment of the order,
// and a valid one becomes the pseudo plan the rest of the shop understands.
func TestPaygPlanSelection(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if PaygActive(cfg) {
		t.Fatal("a fresh shop must not report pay-as-you-go active")
	}
	if _, err := svc.PaygPlan(cfg, 10, 30); !errors.Is(err, ErrShopClosed) {
		t.Fatalf("closed shop err = %v, want ErrShopClosed", err)
	}

	svc = openPaygShop(t)
	cfg, err = svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if !PaygActive(cfg) {
		t.Fatal("an enabled pay-as-you-go must report active")
	}
	for _, bad := range [][2]int64{{0, 30}, {101, 30}, {10, 0}, {10, 61}} {
		if _, err := svc.PaygPlan(cfg, bad[0], int(bad[1])); !errors.Is(err, ErrShopPaygSelection) {
			t.Fatalf("selection %v err = %v, want ErrShopPaygSelection", bad, err)
		}
	}
	plan, err := svc.PaygPlan(cfg, 10, 30)
	if err != nil {
		t.Fatalf("valid selection: %v", err)
	}
	if plan.Id != ShopPaygPlanID || plan.TrafficGB != 10 || plan.Days != 30 || plan.Price != 120_000 {
		t.Fatalf("plan = %#v, want a 10GB/30d payg plan for 120000", plan)
	}
	if plan.Note != "Pay only for what you use" || plan.PerBuyer != cfg.PaygPerBuyer {
		t.Fatalf("plan = %#v, want the owner's note and per-buyer cap", plan)
	}
	if plan.Title() != "10GB/30d" {
		t.Fatalf("title = %q, want 10GB/30d", plan.Title())
	}

	// A shop with the service switched off refuses the plan directly.
	cfg.PaygEnable = false
	if _, err := svc.PaygPlan(cfg, 10, 30); !errors.Is(err, ErrShopPaygOff) {
		t.Fatalf("switched-off payg err = %v, want ErrShopPaygOff", err)
	}
}

// A receipt order carries the computed price and the storewide sale applies to
// it exactly like a fixed plan; the pseudo plan also survives the order rows.
func TestPaygCreateOrderAppliesSale(t *testing.T) {
	svc := openPaygShop(t)
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.SaleEnable = true
	settings.SalePercent = 10
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("enable sale: %v", err)
	}
	order, err := svc.CreatePaygOrder(7001, 10, 30)
	if err != nil {
		t.Fatalf("create payg order: %v", err)
	}
	if order.PlanId != ShopPaygPlanID || order.PlanTitle != "10GB/30d" {
		t.Fatalf("order = %#v, want the payg plan id and title", order)
	}
	if order.TrafficGB != 10 || order.Days != 30 {
		t.Fatalf("order = %#v, want 10GB/30d carried on the row", order)
	}
	if order.OriginalPrice != 120_000 || order.Price != 108_000 || order.DiscountAmount != 12_000 {
		t.Fatalf("order price = %d (original %d, discount %d), want 108000 from 120000",
			order.Price, order.OriginalPrice, order.DiscountAmount)
	}
	if order.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("status = %q, want awaiting receipt", order.Status)
	}
	// One open order at a time still holds for pay-as-you-go.
	if _, err := svc.CreatePaygOrder(7001, 5, 10); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("second open payg order err = %v, want ErrShopOrderPending", err)
	}
}

// Paying a PAYG order from the wallet debits the balance, and a refusal credits
// it back in full.
func TestPaygWalletPaysAndRefundOnReject(t *testing.T) {
	svc := openPaygShop(t)
	if err := svc.CreditWallet(7002, 500_000, model.ShopWalletTopup, 0); err != nil {
		t.Fatalf("credit wallet: %v", err)
	}
	order, err := svc.PayPaygFromWallet(7002, 10, 30)
	if err != nil {
		t.Fatalf("pay payg from wallet: %v", err)
	}
	if order.Status != model.ShopOrderPending || !order.PaidFromWallet || order.Price != 120_000 {
		t.Fatalf("order = %#v, want a pending wallet-paid order for 120000", order)
	}
	if balance, _ := svc.WalletBalance(7002); balance != 380_000 {
		t.Fatalf("balance after payment = %d, want 380000", balance)
	}
	rejected, err := svc.RejectOrder(order.Id, "Card name mismatch")
	if err != nil || !rejected {
		t.Fatalf("reject = %v, %v; want true, nil", rejected, err)
	}
	if balance, _ := svc.WalletBalance(7002); balance != 500_000 {
		t.Fatalf("balance after rejection = %d, want the full 500000 back", balance)
	}
	// A rejected order does not count toward the per-buyer cap.
	if _, err := svc.PayPaygFromWallet(7002, 10, 30); err != nil {
		t.Fatalf("a rejected payg order must not block the next one: %v", err)
	}
}

// The per-buyer cap counts delivered and open PAYG orders together.
func TestPaygPerBuyerLimit(t *testing.T) {
	svc := openPaygShop(t)
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.PaygPerBuyer = 1
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("set per-buyer cap: %v", err)
	}
	if err := database.GetDB().Create(&model.ShopOrder{
		TgUserID: 7003, PlanId: ShopPaygPlanID, Status: model.ShopOrderApproved, Email: "tg7003-x",
	}).Error; err != nil {
		t.Fatalf("seed delivered payg order: %v", err)
	}
	if _, err := svc.CreatePaygOrder(7003, 10, 30); !errors.Is(err, ErrShopPerBuyerLimit) {
		t.Fatalf("over the cap err = %v, want ErrShopPerBuyerLimit", err)
	}
	// Raise the cap and the same buyer may buy again.
	settings.PaygPerBuyer = 2
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("raise per-buyer cap: %v", err)
	}
	if _, err := svc.CreatePaygOrder(7003, 10, 30); err != nil {
		t.Fatalf("under the cap: %v", err)
	}
}

// Pay-as-you-go orders are not a fixed plan, so renewal must refuse them
// instead of looking up an id that can never exist.
func TestPaygOrderCannotBeRenewed(t *testing.T) {
	openPaygShop(t)
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.RenewEnable = true
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("enable renewal: %v", err)
	}
	if _, err := svc.RenewalPlan(&model.ShopOrder{PlanId: ShopPaygPlanID}); !errors.Is(err, ErrShopPlanNotFound) {
		t.Fatalf("payg renewal err = %v, want ErrShopPlanNotFound", err)
	}
}

// Approval of a PAYG order delivers a client with exactly the traffic and days
// the buyer bought, and stamps the order number on the client comment.
func TestPaygOrderDeliveryCreatesTheChosenClient(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	db := database.GetDB()
	inbound := &model.Inbound{
		UserId: 1, Tag: "payg-in", Enable: true, Listen: "203.0.113.5", Port: 443,
		Protocol: model.VLESS, Remark: "payg",
		Settings:       `{"clients":[],"decryption":"none"}`,
		StreamSettings: `{"network":"tcp","security":"none"}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("seed inbound: %v", err)
	}
	svc := &ShopService{}
	if err := svc.SaveSettings(ShopSettings{
		Enable:          true,
		CardNumber:      "1234",
		CardHolder:      "Store",
		InboundIds:      []int{inbound.Id},
		PaygEnable:      true,
		PaygPricePerGB:  5_000,
		PaygPricePerDay: 2_000,
		PaygMinGB:       1,
		PaygMaxGB:       100,
		PaygGBStep:      1,
		PaygMinDays:     1,
		PaygMaxDays:     60,
		PaygDayStep:     1,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
	order, err := svc.CreatePaygOrder(7004, 10, 30)
	if err != nil {
		t.Fatalf("create payg order: %v", err)
	}
	if _, err := svc.AttachReceipt(order.Id, "receipt"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	before := time.Now()
	approved, err := svc.ApproveOrderWithNote(order.Id, "Enjoy")
	if err != nil {
		t.Fatalf("approve payg order: %v", err)
	}
	if approved.Status != model.ShopOrderApproved || approved.Email == "" {
		t.Fatalf("approved = %#v, want an approved order with an email", approved)
	}
	record := model.ClientRecord{}
	if err := db.Where("email = ?", approved.Email).First(&record).Error; err != nil {
		t.Fatalf("delivered client not found: %v", err)
	}
	wantTraffic := int64(10) * 1024 * 1024 * 1024
	if record.TotalGB != wantTraffic {
		t.Fatalf("client traffic = %d, want %d", record.TotalGB, wantTraffic)
	}
	low := before.AddDate(0, 0, 30).UnixMilli() - 1000
	high := time.Now().AddDate(0, 0, 30).UnixMilli() + 1000
	if record.ExpiryTime < low || record.ExpiryTime > high {
		t.Fatalf("client expiry = %d, want about 30 days from now", record.ExpiryTime)
	}
	if record.TgID != 7004 {
		t.Fatalf("client tg id = %d, want 7004", record.TgID)
	}
	if record.Comment != "shop order #"+strconv.Itoa(approved.Id) {
		t.Fatalf("client comment = %q, want the order number", record.Comment)
	}
}
