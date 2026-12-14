package tgbot

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// A delivery that cannot run has to say why: the admin used to read a bare
// "Error in operation" and had no way to know the shop had no sales inbound.
func TestApproveWithoutInboundNamesTheCause(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t) // the shop names inbound 1, which does not exist
	setTestAdmins(t, 1)
	order := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.approveShopOrder(781, order.Id, "cb-approve")

	answer := callbackAnswerText(calls())
	if answer == "" {
		t.Fatal("the tap was left unanswered")
	}
	if answer == tb.I18nBot("tgbot.answers.errorOperation") {
		t.Fatalf("the tap answered the generic error: %q", answer)
	}
	if !strings.Contains(answer, "inbound") {
		t.Fatalf("answer = %q, want it to name the missing sales inbound", answer)
	}
	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending {
		t.Fatalf("status = %s, want the order still pending after the refusal", stored.Status)
	}
}

// The approve button outlives the order: once the panel or the wallet delivered
// it, the tap must say the order is handled instead of "error".
func TestStaleApproveSaysTheOrderIsHandled(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	setTestAdmins(t, 1)
	order := seedShopOrder(t, 4242, model.ShopOrderApproved, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.approveShopOrder(782, order.Id, "cb-approve")

	answer := callbackAnswerText(calls())
	if !strings.Contains(answer, "approved") || !strings.Contains(answer, "no longer waiting") {
		t.Fatalf("answer = %q, want the order's own status and the reason", answer)
	}
	if joined := joinedCalls(calls()); !strings.Contains(joined, "Shop orders") {
		t.Fatalf("the list was not redrawn after the stale tap:\n%s", joined)
	}
}

// A refusal with saved reasons offers a "no reason" button that really refuses:
// it used to carry the picker's own callback and reopened the same menu.
func TestRejectWithoutAReasonRefusesTheOrder(t *testing.T) {
	localizeWithRealBundle(t)
	saveRejectReasons(t, []string{"No receipt", "Wrong amount"})
	order := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())
	id := strconv.Itoa(order.Id)

	tb, calls := newScreenTgbot(t, false)
	tb.screenShopRejectReasons(783, order.Id, "cb-picker")
	want := shopCallbackRejectReason + " " + id + " -1"
	if joined := joinedCalls(calls()); !strings.Contains(joined, want) {
		t.Fatalf("the picker's no-reason button does not carry %q:\n%s", want, joined)
	}

	tb, calls = newScreenTgbot(t, false)
	tb.rejectShopOrderByPreset(784, order.Id, -1, "cb-no-reason")
	if answer := callbackAnswerText(calls()); !strings.Contains(answer, "rejected") {
		t.Fatalf("answer = %q, want the refusal confirmed", answer)
	}
	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderRejected || stored.RejectReason != "" {
		t.Fatalf("order = %#v, want it rejected with no note", stored)
	}
}

// A note deleted after the picker was drawn cannot be sent, and the tap says so
// instead of quietly delivering without it.
func TestStaleRejectReasonSaysItIsGone(t *testing.T) {
	localizeWithRealBundle(t)
	saveRejectReasons(t, []string{"No receipt"})
	order := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())

	tb, calls := newScreenTgbot(t, false)
	tb.rejectShopOrderByPreset(785, order.Id, 5, "cb-bad")

	answer := callbackAnswerText(calls())
	if !strings.Contains(answer, "no longer available") {
		t.Fatalf("answer = %q, want the saved note named as gone", answer)
	}
	stored, err := (&service.ShopService{}).GetOrder(order.Id)
	if err != nil {
		t.Fatalf("get order: %v", err)
	}
	if stored.Status != model.ShopOrderPending {
		t.Fatalf("status = %s, want the stale button to change nothing", stored.Status)
	}
}

// The read and the claim are two steps: when another surface handles the order
// between them, the failure names the state the order now has.
func TestApproveRaceNamesTheStoredState(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	setTestAdmins(t, 1)
	order := seedShopOrder(t, 4242, model.ShopOrderPending, time.Now().UnixMilli())

	// The copy the tap read still says pending; the stored row was approved by
	// the panel in the meantime.
	stale := *order
	if err := database.GetDB().Model(&model.ShopOrder{}).Where("id = ?", order.Id).
		Update("status", model.ShopOrderApproved).Error; err != nil {
		t.Fatalf("approve in the panel: %v", err)
	}

	tb, calls := newScreenTgbot(t, false)
	tb.shopActionFailure(&stale, service.ErrShopOrderNotPending, "cb-race")

	answer := callbackAnswerText(calls())
	if !strings.Contains(answer, "approved") {
		t.Fatalf("answer = %q, want the status the order really has", answer)
	}
	if strings.Contains(answer, "pending now") {
		t.Fatalf("answer = %q, want the stale copy ignored", answer)
	}
}
