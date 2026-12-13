package tgbot

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mymmrac/telego"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

func TestShopInboundPickerPreservesAndTogglesMultipleInbounds(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	tb, _ := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	for _, inbound := range []*model.Inbound{
		{Id: 1, Enable: true, Port: 20001, Protocol: model.VLESS, Tag: "shop-one"},
		{Id: 2, Enable: true, Port: 20002, Protocol: model.VLESS, Tag: "shop-two"},
	} {
		if err := database.GetDB().Create(inbound).Error; err != nil {
			t.Fatal(err)
		}
	}
	cfg := &service.ShopConfig{InboundIds: []int{1}, Plans: service.DefaultShopPlans()}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	shopCallback(t, tb, 7070, "shopcfg_pick 2", true)
	cfg, err := tb.shopService.GetConfig()
	if err != nil || !slices.Equal(cfg.InboundIds, []int{1, 2}) {
		t.Fatalf("select second inbound = %v, %v; want both", cfg.InboundIds, err)
	}
	shopCallback(t, tb, 7070, "shopcfg_pick 1", true)
	cfg, err = tb.shopService.GetConfig()
	if err != nil || !slices.Equal(cfg.InboundIds, []int{2}) {
		t.Fatalf("deselect first inbound = %v, %v; want second", cfg.InboundIds, err)
	}
	shopCallback(t, tb, 7070, "shopcfg_pick 999", true)
	cfg, err = tb.shopService.GetConfig()
	if err != nil || !slices.Equal(cfg.InboundIds, []int{2}) {
		t.Fatalf("unknown inbound changed selection = %v, %v", cfg.InboundIds, err)
	}
}

func TestShopInboundPickerShowsDeletedSelectionsForRemoval(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	tb, calls := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	cfg := &service.ShopConfig{InboundIds: []int{777}, Plans: service.DefaultShopPlans()}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	tb.screenShopInboundPicker(7070)
	found := false
	for _, call := range calls() {
		raw, ok := call.Payload["reply_markup"].(string)
		if !ok {
			continue
		}
		var markup telego.InlineKeyboardMarkup
		if err := json.Unmarshal([]byte(raw), &markup); err != nil {
			t.Fatal(err)
		}
		for _, row := range markup.InlineKeyboard {
			for _, button := range row {
				found = found || button.CallbackData == "shopcfg_pick 777"
			}
		}
	}
	if !found {
		t.Fatal("the deleted inbound must still be shown so the administrator can remove it")
	}
	shopCallback(t, tb, 7070, "shopcfg_pick 777", true)
	cfg, err := tb.shopService.GetConfig()
	if err != nil || len(cfg.InboundIds) != 0 {
		t.Fatalf("deleted selection after removal = %v, %v", cfg.InboundIds, err)
	}
}

func shopCallback(t *testing.T, tb *Tgbot, userID int64, data string, admin bool) {
	t.Helper()
	tb.answerCallback(&telego.CallbackQuery{
		ID: "shop-tap", From: telego.User{ID: userID}, Data: data,
		Message: &telego.Message{Chat: telego.Chat{ID: userID}},
	}, admin)
}

func shopPayButton(t *testing.T, calls []apiCall) string {
	t.Helper()
	for _, call := range calls {
		raw, ok := call.Payload["reply_markup"].(string)
		if !ok {
			continue
		}
		var markup telego.InlineKeyboardMarkup
		if err := json.Unmarshal([]byte(raw), &markup); err != nil {
			t.Fatalf("decode shop keyboard: %v", err)
		}
		for _, row := range markup.InlineKeyboard {
			for _, button := range row {
				if strings.HasPrefix(button.CallbackData, "shop_pay ") {
					return button.CallbackData
				}
			}
		}
	}
	t.Fatalf("payment button not sent: %v", methods(calls))
	return ""
}

func TestShopOrderUsesTheTermsShownBeforePayment(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	tb, calls := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	cfg := &service.ShopConfig{
		Enable: true, CardNumber: "1111", CardHolder: "Holder", InboundIds: []int{1},
		Plans: []service.ShopPlan{{Id: "plan", TrafficGB: 30, Days: 30, Price: 120000}},
	}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatalf("save shop: %v", err)
	}
	shopCallback(t, tb, 7070, "shop_plan plan", false)
	pay := shopPayButton(t, calls())
	cfg.Plans[0].Price, cfg.Plans[0].TrafficGB = 200000, 10
	cfg.CardNumber, cfg.InboundIds = "2222", []int{2}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatalf("change shop: %v", err)
	}
	shopCallback(t, tb, 7070, pay, false)
	orders, err := tb.shopService.OrdersOfUser(7070, 10)
	if err != nil || len(orders) != 1 {
		t.Fatalf("orders = %#v, %v; want one", orders, err)
	}
	if orders[0].Price != 120000 || orders[0].TrafficGB != 30 || orders[0].InboundIds != "[1]" || orders[0].CardNumber != "1111" || orders[0].CardHolder != "Holder" {
		t.Fatalf("order no longer matches the shown terms: %#v", orders[0])
	}
}

func TestAdminCanOpenTheShopPlan(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	tb, calls := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	cfg := &service.ShopConfig{
		Enable: true, CardNumber: "1111", InboundIds: []int{1},
		Plans: []service.ShopPlan{{Id: "plan", TrafficGB: 30, Days: 30, Price: 120000}},
	}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatalf("save shop: %v", err)
	}
	shopCallback(t, tb, 7070, "shop_plan plan", true)
	_ = shopPayButton(t, calls())
}

func TestShopPaymentButtonSurvivesRestartAndShopDisabling(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x-ui.db")
	dbtest.InitDB(t, path)
	tb, calls := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	cfg := &service.ShopConfig{
		Enable: true, CardNumber: "1111", InboundIds: []int{1},
		Plans: []service.ShopPlan{{Id: "plan", TrafficGB: 30, Days: 30, Price: 120000}},
	}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatalf("save shop: %v", err)
	}
	shopCallback(t, tb, 7070, "shop_plan plan", false)
	pay := shopPayButton(t, calls())
	cfg.Enable, cfg.Plans = false, []service.ShopPlan{}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatalf("disable shop: %v", err)
	}
	if err := database.CloseDB(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	if err := database.InitDB(path); err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	shopCallback(t, tb, 7070, pay, false)
	orders, err := tb.shopService.OrdersOfUser(7070, 10)
	if err != nil || len(orders) != 1 || orders[0].Price != 120000 || orders[0].CardNumber != "1111" {
		t.Fatalf("payment after restart = %#v, %v; want the original offer", orders, err)
	}
}

func TestShopPlanInputAcceptsPersianDigitsAndRejectsOutOfRangeValues(t *testing.T) {
	plans, ok := parseShopPlans("۳۰،۳۰،۱۲۰۰۰۰\n۶۰،۳۰،۲۰۰۰۰۰")
	if !ok || len(plans) != 2 || plans[0].TrafficGB != 30 || plans[0].Days != 30 || plans[0].Price != 120000 || plans[1].TrafficGB != 60 || plans[1].Price != 200000 {
		t.Fatalf("Persian plan input = %#v, %t", plans, ok)
	}
	for _, raw := range []string{"10001,30,1", "30,3651,1", "30,30,9007199254740992"} {
		if plans, ok := parseShopPlans(raw); ok {
			t.Fatalf("out-of-range plan %q accepted: %#v", raw, plans)
		}
	}
}

func TestShopCategoryEscapesHTMLInTelegramScreen(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	tb, calls := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	cfg := &service.ShopConfig{
		Enable: true, CardNumber: "1234", InboundIds: []int{1},
		Plans: []service.ShopPlan{{Id: "plan", Category: "A & <B>", TrafficGB: 30, Days: 30, Price: 1}},
	}
	if err := tb.shopService.SaveConfig(cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	tb.screenShopCategory(1234, 0)
	for _, call := range calls() {
		if strings.Contains(call.text(), "A &amp; &lt;B&gt;") {
			return
		}
	}
	t.Fatalf("category screen did not escape HTML: %#v", calls())
}

func TestBotShopApprovalDoesNotDeliverOnlyTheRemainingInbounds(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	tb, calls := newScreenTgbot(t, false)
	localizeWithRealBundle(t)
	inbound := &model.Inbound{Tag: "shop-test", Enable: true, Port: 20532, Protocol: model.VLESS, Settings: `{"clients":[]}`}
	if err := database.GetDB().Create(inbound).Error; err != nil {
		t.Fatalf("create inbound: %v", err)
	}
	order, err := tb.shopService.CreateOrder(7070, service.DefaultShopPlans()[0], []int{inbound.Id, 987654})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	tb.approveShopOrder(1234, order.Id, "callback")
	got, err := tb.shopService.GetOrder(order.Id)
	if err != nil || got.Status != model.ShopOrderPending || got.Email != "" {
		t.Fatalf("order after failed approval = %#v, %v; want pending without email", got, err)
	}
	var count int64
	if err := database.GetDB().Model(&model.ClientRecord{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("client records = %d, %v; want none", count, err)
	}
	restored := &model.Inbound{Id: 987654, Tag: "shop-restored", Enable: true, Port: 20533, Protocol: model.VLESS, Settings: `{"clients":[]}`}
	if err := database.GetDB().Create(restored).Error; err != nil {
		t.Fatalf("restore inbound: %v", err)
	}
	setBroadcastRunning(t, true)
	tb.approveShopOrder(1234, order.Id, "retry")
	got, err = tb.shopService.GetOrder(order.Id)
	if err != nil || got.Status != model.ShopOrderApproved || got.Email == "" {
		t.Fatalf("order after retry = %#v, %v; want approved with email", got, err)
	}
	for _, call := range calls() {
		if call.Method == "sendMessage" && fmt.Sprint(call.Payload["chat_id"]) == "7070" && strings.Contains(call.text(), got.Email) {
			return
		}
	}
	t.Fatal("buyer did not receive the approved order message")
}
