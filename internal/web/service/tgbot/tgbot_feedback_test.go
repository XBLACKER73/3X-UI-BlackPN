package tgbot

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// openFeedbackBotShop opens the shop with the feedback question on a one-hour
// wait, so an order placed three hours ago is already due.
func openFeedbackBotShop(t *testing.T, enable bool) {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &service.ShopService{}
	if err := svc.SaveSettings(service.ShopSettings{
		Enable:             true,
		CardNumber:         "1234",
		CardHolder:         "Store",
		InboundIds:         []int{1},
		FeedbackEnable:     enable,
		FeedbackDelayHours: 1,
	}); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// seedDueOrder stores a delivered order old enough for its question.
func seedDueOrder(t *testing.T, tgUserID int64) *model.ShopOrder {
	t.Helper()
	delivered := time.Now().Add(-3 * time.Hour).UnixMilli()
	order := seedShopOrder(t, tgUserID, model.ShopOrderApproved, delivered)
	if err := database.GetDB().Model(&model.ShopOrder{}).Where("id = ?", order.Id).
		UpdateColumn("updated_at", delivered).Error; err != nil {
		t.Fatalf("pin updated_at: %v", err)
	}
	return order
}

// The buyer is asked once with both answers, and the tap reaches the admins with
// the order's name; a second tap neither rewrites the answer nor repeats it.
func TestFeedbackAskedOnceAndRateReachesAdmins(t *testing.T) {
	localizeWithRealBundle(t)
	openFeedbackBotShop(t, true)
	sendAsRunning(t)
	setTestAdmins(t, 5151)
	order := seedDueOrder(t, 4242)
	id := strconv.Itoa(order.Id)

	tb, calls := newScreenTgbot(t, false)
	tb.askShopFeedback()
	question := joinedCalls(calls())
	if !strings.Contains(question, "How was your 10 GB purchase") {
		t.Fatalf("the question does not name the purchase:\n%s", question)
	}
	if !strings.Contains(question, cbShopFeedbackUp+" "+id) ||
		!strings.Contains(question, cbShopFeedbackDown+" "+id) {
		t.Fatalf("the question carries no answer buttons:\n%s", question)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.askShopFeedback()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a second sweep asked %v; want nothing", texts)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.rateShopOrder(4242, 4242, order.Id, model.ShopFeedbackUp, "cb-rate")
	joined := joinedCalls(calls())
	if !strings.Contains(joined, "Thanks for the feedback") {
		t.Fatalf("the buyer saw no thanks:\n%s", joined)
	}
	if !strings.Contains(joined, "Feedback for order #"+id) {
		t.Fatalf("the admins saw no feedback:\n%s", joined)
	}
	if !strings.Contains(joined, "Good") {
		t.Fatalf("the admins saw no verdict:\n%s", joined)
	}

	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.FeedbackRating != model.ShopFeedbackUp {
		t.Fatalf("rating = %q; want up", stored.FeedbackRating)
	}

	// A second tap changes nothing and messages nobody.
	tb, calls = newScreenTgbot(t, false)
	tb.rateShopOrder(4242, 4242, order.Id, model.ShopFeedbackDown, "cb-again")
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a second tap sent %v; want nothing", texts)
	}
	stored, err = (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.FeedbackRating != model.ShopFeedbackUp {
		t.Fatalf("rating = %q; want the first answer kept", stored.FeedbackRating)
	}
}

// A stranger pressing a forwarded button cannot rate someone else's order.
func TestFeedbackRatingIsOnlyTheBuyer(t *testing.T) {
	localizeWithRealBundle(t)
	openFeedbackBotShop(t, true)
	sendAsRunning(t)
	setTestAdmins(t, 5152)
	order := seedDueOrder(t, 4243)

	tb, calls := newScreenTgbot(t, false)
	tb.rateShopOrder(9999, 9999, order.Id, model.ShopFeedbackDown, "cb-stranger")
	if joined := joinedCalls(calls()); strings.Contains(joined, "Feedback for order") {
		t.Fatalf("a stranger's tap reached the admins:\n%s", joined)
	}
	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.FeedbackRating != "" {
		t.Fatalf("rating = %q; want none", stored.FeedbackRating)
	}
}

// A switched-off question asks nobody, even for an old delivery.
func TestFeedbackStaysQuietWhenOff(t *testing.T) {
	localizeWithRealBundle(t)
	openFeedbackBotShop(t, false)
	sendAsRunning(t)
	seedDueOrder(t, 4244)

	tb, calls := newScreenTgbot(t, false)
	tb.askShopFeedback()
	if texts := sentTexts(calls()); len(texts) != 0 {
		t.Fatalf("a switched-off question asked %v; want nothing", texts)
	}
}
