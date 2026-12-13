package tgbot

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/locale"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"

	"github.com/nicksnyder/go-i18n/v2/i18n"
	"golang.org/x/text/language"
)

// seedShopClient stores one client with a subscription id on an enabled inbound,
// the minimum GetClientByEmail needs to read it back.
func seedShopClient(t *testing.T, email, subID string) {
	t.Helper()
	const uuid = "11111111-2222-4333-8444-555555555555"
	db := database.GetDB()
	inbound := &model.Inbound{
		UserId: 1, Tag: "shop-in", Enable: true, Listen: "203.0.113.5", Port: 443,
		Protocol: model.VLESS, Remark: "shop",
		Settings: `{"clients":[{"id":"` + uuid + `","email":"` + email + `","subId":"` + subID + `","enable":true}],"decryption":"none"}`,
	}
	if err := db.Create(inbound).Error; err != nil {
		t.Fatalf("seed inbound: %v", err)
	}
	record := &model.ClientRecord{Email: email, SubID: subID, UUID: uuid, Enable: true}
	if err := db.Create(record).Error; err != nil {
		t.Fatalf("seed client: %v", err)
	}
	if err := db.Create(&model.ClientInbound{ClientId: record.Id, InboundId: inbound.Id}).Error; err != nil {
		t.Fatalf("seed client_inbound: %v", err)
	}
	if err := db.Create(&xray.ClientTraffic{InboundId: inbound.Id, Email: email, Enable: true}).Error; err != nil {
		t.Fatalf("seed traffic: %v", err)
	}
}

func seedShopSubSettings(t *testing.T, subURI string) {
	t.Helper()
	db := database.GetDB()
	for key, value := range map[string]string{
		"subEnable": "true",
		"subURI":    subURI,
	} {
		if err := db.Exec("INSERT INTO settings (key, value) VALUES (?, ?)", key, value).Error; err != nil {
			t.Fatalf("seed setting %s: %v", key, err)
		}
	}
}

// The bot must hand out the link the panel's own subscription settings define,
// not a URL it built by hand: subURI + subId, exactly like the client page.
func TestBuildSubscriptionURLsFollowsPanelSubURI(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedShopClient(t, "buyer@example.test", "sub-abc")
	seedShopSubSettings(t, "https://panel.example/sub/")

	subURL, jsonURL, err := (&Tgbot{}).buildSubscriptionURLs("buyer@example.test")
	if err != nil {
		t.Fatalf("build subscription URLs: %v", err)
	}
	if subURL != "https://panel.example/sub/sub-abc" {
		t.Fatalf("subURL = %q, want the panel's subURI + subId", subURL)
	}
	if jsonURL != "" {
		t.Fatalf("jsonURL = %q, want empty while JSON subscriptions are off", jsonURL)
	}
}

func shopDeliveryLocalizer(t *testing.T) {
	t.Helper()
	bundle := i18n.NewBundle(language.MustParse("en-US"))
	bundle.RegisterUnmarshalFunc("json", json.Unmarshal)
	_ = bundle.AddMessages(language.MustParse("en-US"),
		&i18n.Message{ID: "tgbot.messages.shopDelivery", Other: "Order #{{ .Order }} approved\n{{ .URL }}"},
		&i18n.Message{ID: "tgbot.noValue", Other: "—"},
	)
	orig := locale.SwapBotLocalizer(i18n.NewLocalizer(bundle, "en-US"))
	t.Cleanup(func() { locale.SwapBotLocalizer(orig) })
}

// Approval delivers one message: the QR photo whose caption carries the link,
// not a link message followed by a pile of raw share links.
func TestDeliverShopOrderSendsOneMessageWithTheLink(t *testing.T) {
	sent := recordingBotServer(t)
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedShopClient(t, "delivered@example.test", "sub-buy")
	seedShopSubSettings(t, "https://panel.example/sub/")
	shopDeliveryLocalizer(t)

	(&Tgbot{}).deliverShopOrder(&model.ShopOrder{
		Id:       12,
		TgUserID: ownerTgID,
		Email:    "delivered@example.test",
	})

	messages := sent()
	if len(messages) != 1 {
		t.Fatalf("delivered %d messages, want exactly one with the QR", len(messages))
	}
	if !strings.Contains(messages[0], "https://panel.example/sub/sub-buy") {
		t.Fatalf("delivery = %q, want the subscription link in it", messages[0])
	}
	if !strings.Contains(messages[0], "12") {
		t.Fatalf("delivery = %q, want the order number in it", messages[0])
	}
}
