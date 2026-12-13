package service

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/web/runtime"
)

func TestShopGetConfigReturnsEmptyInboundIDsWithoutStoredConfig(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))

	cfg, err := (&ShopService{}).GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.InboundIds == nil || len(cfg.InboundIds) != 0 {
		t.Fatalf("inboundIds = %#v, want an empty array", cfg.InboundIds)
	}
}

func TestShopApprovalReopensOrderAfterPanic(t *testing.T) {
	setupBulkDB(t)
	inbound := mkInbound(t, 20539, model.VLESS, `{"clients":[]}`)
	svc := &ShopService{}
	order, err := svc.CreateOrder(7072, DefaultShopPlans()[0], []int{inbound.Id})
	if err != nil {
		t.Fatal(err)
	}
	const callback = "test:panic-after-shop-claim"
	db := database.GetDB()
	if err := db.Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if row, ok := tx.Statement.Dest.(*model.ShopOrder); ok && row.Status == model.ShopOrderProcessing {
			panic("injected approval panic")
		}
	}); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("approval did not panic")
			}
		}()
		_, _ = svc.ApproveOrder(order.Id)
	}()
	if err := db.Callback().Query().Remove(callback); err != nil {
		t.Fatal(err)
	}
	got, err := svc.GetOrder(order.Id)
	if err != nil || got.Status != model.ShopOrderPending || got.DeliveryEmail == "" {
		t.Fatalf("order after panic = %#v, %v; want retryable reserved order", got, err)
	}
	if _, err := svc.ApproveOrder(order.Id); err != nil {
		t.Fatalf("retry after panic: %v", err)
	}
}

func TestShopApprovalWaitsForDeferredNodeDelivery(t *testing.T) {
	setupClientNodeOrderDB(t)
	useTestRuntimeManager(t)
	fake := newFakeNodeHTTP(t)
	inbound := realNodeInbound(t, fake, 40325, nil)
	fake.mu.Lock()
	fake.pendingClientAcks = 1
	fake.mu.Unlock()
	svc := &ShopService{}
	order, err := svc.CreateOrder(7073, DefaultShopPlans()[0], []int{inbound.Id})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		if _, err := svc.ApproveOrder(order.Id); err == nil {
			t.Fatalf("approval attempt %d = %v; want pending node delivery", attempt+1, err)
		}
		got, err := svc.GetOrder(order.Id)
		if err != nil || got.Status != model.ShopOrderPending || got.Email != "" {
			t.Fatalf("order while node pending = %#v, %v", got, err)
		}
	}
}

func TestShopApprovalRetryAfterNodeReconciliation(t *testing.T) {
	peer, node, inbounds, _ := setupGroupedCreatePeer(t)
	peer.respond = func(w http.ResponseWriter, _ *http.Request, _ ClientCreatePayload, _ func(int)) {
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}
	svc := &ShopService{}
	order, err := svc.CreateOrder(7074, DefaultShopPlans()[0], []int{inbounds[0].Id, inbounds[1].Id})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ApproveOrder(order.Id); !errors.Is(err, ErrShopNodePending) {
		t.Fatalf("failed node delivery = %v", err)
	}
	if _, err := svc.ApproveOrder(order.Id); !errors.Is(err, ErrShopNodePending) {
		t.Fatalf("retry before reconciliation = %v", err)
	}
	peer.respond = nil
	cleared, _, err := (&InboundService{}).ReconcileScheduledNode(t.Context(), runtime.GetManager(), node, &NodeConfigFence{})
	if err != nil || !cleared {
		t.Fatalf("node reconciliation cleared=%t err=%v", cleared, err)
	}
	delivered, err := svc.ApproveOrder(order.Id)
	if err != nil || delivered.Status != model.ShopOrderApproved {
		t.Fatalf("approval after reconciliation = %#v, %v", delivered, err)
	}
	var clients []model.ClientRecord
	if err := database.GetDB().Where("tg_id = ?", 7074).Find(&clients).Error; err != nil || len(clients) != 1 || clients[0].Email != delivered.Email {
		t.Fatalf("delivered clients = %#v, %v", clients, err)
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	for _, settings := range peer.settings {
		if !strings.Contains(settings, delivered.Email) {
			t.Fatalf("node did not receive the delivered client: %s", settings)
		}
	}
}

func TestShopApprovalRetryReusesPartiallyCreatedClient(t *testing.T) {
	_, _, inbounds, _ := setupGroupedCreatePeer(t)
	db := database.GetDB()
	rejectGroupedCreateSettings(t, db, inbounds[0].Id)
	svc := &ShopService{}
	ids := []int{inbounds[0].Id, inbounds[1].Id}
	order, err := svc.CreateOrder(7071, DefaultShopPlans()[0], ids)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := svc.ApproveOrder(order.Id); err == nil || !strings.Contains(err.Error(), "forced create rollback") {
		t.Fatalf("partial approval error = %v, want forced create rollback", err)
	}
	var partial model.ClientRecord
	if err := db.Where("tg_id = ?", 7071).First(&partial).Error; err != nil {
		t.Fatalf("find partially created client: %v", err)
	}
	got, err := svc.GetOrder(order.Id)
	if err != nil || got.Status != model.ShopOrderPending || got.Email != "" {
		t.Fatalf("order after failed approval = %#v, %v; want pending without delivered email", got, err)
	}
	if rejected, err := svc.RejectOrder(order.Id); rejected || !errors.Is(err, ErrShopOrderHasClient) {
		t.Fatalf("reject partially delivered order = %t, %v; want ErrShopOrderHasClient", rejected, err)
	}
	dropTrigger := "DROP TRIGGER reject_grouped_create"
	if db.Name() == database.DialectPostgres {
		dropTrigger += " ON inbounds"
	}
	if err := db.Exec(dropTrigger).Error; err != nil {
		t.Fatalf("remove injected failure: %v", err)
	}
	delivered, err := svc.ApproveOrder(order.Id)
	if err != nil || delivered.Email != partial.Email || delivered.Status != model.ShopOrderApproved {
		t.Fatalf("retry = %#v, %v; want approved client %q", delivered, err, partial.Email)
	}
	var clients []model.ClientRecord
	if err := db.Where("tg_id = ?", 7071).Find(&clients).Error; err != nil || len(clients) != 1 || clients[0].SubID != partial.SubID {
		t.Fatalf("buyer clients = %#v, %v; want the original client", clients, err)
	}
	linked, err := (&ClientService{}).GetInboundIdsForRecord(partial.Id)
	slices.Sort(ids)
	if err != nil || !slices.Equal(linked, ids) {
		t.Fatalf("client inbounds = %v, %v; want %v", linked, err, ids)
	}
}

func TestShopQuoteIsBuyerBoundSingleUseAndSurvivesFailedOrderWrite(t *testing.T) {
	setupBulkDB(t)
	svc := &ShopService{}
	cfg := &ShopConfig{Enable: true, CardNumber: "1111", CardHolder: "Holder", InboundIds: []int{1, 2}}
	plan := DefaultShopPlans()[0]
	quote, err := svc.CreateQuote(7070, cfg, plan)
	if err != nil {
		t.Fatalf("create quote: %v", err)
	}
	if _, err := svc.CreateOrderFromQuote(7071, quote.Token); !errors.Is(err, ErrShopQuoteUnavailable) {
		t.Fatalf("foreign buyer's quote result = %v, want ErrShopQuoteUnavailable", err)
	}
	injected := errors.New("injected order write failure")
	const callback = "test:reject-shop-order-insert"
	if err := database.GetDB().Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.ShopOrder); ok {
			_ = tx.AddError(injected)
		}
	}); err != nil {
		t.Fatalf("install order failure: %v", err)
	}
	t.Cleanup(func() { _ = database.GetDB().Callback().Create().Remove(callback) })
	if _, err := svc.CreateOrderFromQuote(7070, quote.Token); !errors.Is(err, injected) {
		t.Fatalf("failed order write = %v, want injected error", err)
	}
	if err := database.GetDB().Callback().Create().Remove(callback); err != nil {
		t.Fatalf("remove order failure: %v", err)
	}
	order, err := svc.CreateOrderFromQuote(7070, quote.Token)
	if err != nil {
		t.Fatalf("retry quote after failed write: %v", err)
	}
	if order.Price != plan.Price || order.TrafficGB != plan.TrafficGB || order.CardNumber != "1111" || order.CardHolder != "Holder" || order.InboundIds != "[1,2]" {
		t.Fatalf("order does not preserve the payment terms: %#v", order)
	}
	rejected, err := svc.RejectOrder(order.Id)
	if err != nil || !rejected {
		t.Fatalf("reject order = %t, %v", rejected, err)
	}
	if _, err := svc.CreateOrderFromQuote(7070, quote.Token); !errors.Is(err, ErrShopQuoteUnavailable) {
		t.Fatalf("replayed quote result = %v, want ErrShopQuoteUnavailable", err)
	}
}

func TestShopApprovalDoesNotDeliverOnlyTheRemainingInbounds(t *testing.T) {
	setupBulkDB(t)
	inbound := mkInbound(t, 20531, model.VLESS, `{"clients":[]}`)
	svc := &ShopService{}
	order, err := svc.CreateOrder(7070, DefaultShopPlans()[0], []int{inbound.Id, 987654})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := svc.ApproveOrder(order.Id); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("approve with missing inbound: %v, want record not found", err)
	}
	got, err := svc.GetOrder(order.Id)
	if err != nil || got.Status != model.ShopOrderPending || got.Email != "" {
		t.Fatalf("order after failed approval = %#v, %v; want pending without email", got, err)
	}
	var count int64
	if err := database.GetDB().Model(&model.ClientRecord{}).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("client records = %d, %v; want none", count, err)
	}
	restored := &model.Inbound{Id: 987654, Tag: "restored-shop", Enable: true, Port: 20533, Protocol: model.VLESS, Settings: `{"clients":[]}`}
	if err := database.GetDB().Create(restored).Error; err != nil {
		t.Fatalf("restore inbound: %v", err)
	}
	delivered, err := svc.ApproveOrder(order.Id)
	if err != nil || delivered.Status != model.ShopOrderApproved || delivered.Email == "" {
		t.Fatalf("approval after restoring inbound = %#v, %v", delivered, err)
	}
	var client model.ClientRecord
	if err := database.GetDB().Where("email = ?", delivered.Email).First(&client).Error; err != nil {
		t.Fatalf("find delivered client: %v", err)
	}
	ids, err := (&ClientService{}).GetInboundIdsForRecord(client.Id)
	if err != nil || len(ids) != 2 || ids[0] != inbound.Id || ids[1] != restored.Id {
		t.Fatalf("delivered inbounds = %v, %v; want [%d %d]", ids, err, inbound.Id, restored.Id)
	}
}

func TestShopGetConfigNormalizesNullInboundIDs(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	if err := database.GetDB().Create(&model.ShopConfig{Id: shopConfigRowID, InboundIds: "null"}).Error; err != nil {
		t.Fatalf("create legacy shop config: %v", err)
	}

	cfg, err := (&ShopService{}).GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if cfg.InboundIds == nil || len(cfg.InboundIds) != 0 {
		t.Fatalf("inboundIds = %#v, want an empty array", cfg.InboundIds)
	}
}

func TestShopSaveEmptyPlansDoesNotRestoreDefaults(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	cfg := &ShopConfig{Plans: []ShopPlan{}, InboundIds: []int{}}
	if err := svc.SaveConfig(cfg); err != nil {
		t.Fatalf("save empty plans: %v", err)
	}
	got, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if got.Plans == nil || len(got.Plans) != 0 {
		t.Fatalf("plans = %#v, want an empty array", got.Plans)
	}
}

func TestShopSaveCanDisableAndClearSettings(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	cfg := &ShopConfig{Enable: true, CardNumber: "1234", CardHolder: "Example", InboundIds: []int{1}, Plans: DefaultShopPlans()}
	if err := svc.SaveConfig(cfg); err != nil {
		t.Fatalf("save initial config: %v", err)
	}
	cfg = &ShopConfig{InboundIds: []int{}, Plans: []ShopPlan{}}
	if err := svc.SaveConfig(cfg); err != nil {
		t.Fatalf("clear config: %v", err)
	}
	got, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	if got.Enable || got.CardNumber != "" || got.CardHolder != "" || len(got.InboundIds) != 0 || len(got.Plans) != 0 {
		t.Fatalf("config = %#v, want disabled and empty settings", got)
	}
}

func TestShopSaveRejectsInvalidOrDuplicatePlansWithoutChangingStoredSettings(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	original := DefaultShopPlans()[0]
	if err := svc.SaveConfig(&ShopConfig{Plans: []ShopPlan{original}}); err != nil {
		t.Fatalf("save initial config: %v", err)
	}
	for _, tc := range []struct {
		name  string
		plans []ShopPlan
		want  string
	}{
		{"empty ID", []ShopPlan{{TrafficGB: 1, Days: 1, Price: 1}}, "invalid shop plan"},
		{"excessive traffic", []ShopPlan{{Id: "large", TrafficGB: 10001, Days: 1, Price: 1}}, "invalid shop plan"},
		{"excessive duration", []ShopPlan{{Id: "long", TrafficGB: 1, Days: 3651, Price: 1}}, "invalid shop plan"},
		{"negative price", []ShopPlan{{Id: "negative", TrafficGB: 1, Days: 1, Price: -1}}, "invalid shop plan"},
		{"unsafe price", []ShopPlan{{Id: "unsafe", TrafficGB: 1, Days: 1, Price: 9007199254740992}}, "invalid shop plan"},
		{"duplicate ID", []ShopPlan{original, original}, "duplicate shop plan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := svc.SaveConfig(&ShopConfig{Plans: tc.plans})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("save invalid plans = %v, want %q", err, tc.want)
			}
			got, err := svc.GetConfig()
			if err != nil || len(got.Plans) != 1 || got.Plans[0] != original {
				t.Fatalf("stored config changed after invalid save: %#v, %v", got, err)
			}
		})
	}
}

// A second pending order would let one buyer reserve two configs and ask for a
// single payment, so the shop refuses it.
func TestShopOrderPendingBlocksASecondOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}
	plan := DefaultShopPlans()[0]

	if _, err := svc.CreateOrder(4242, plan, []int{1}); err != nil {
		t.Fatalf("first order: %v", err)
	}
	if _, err := svc.CreateOrder(4242, plan, []int{1}); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("second order err = %v, want ErrShopOrderPending", err)
	}
}

// Two admins can tap Approve on the same order; only the first tap may own the
// delivery, or the buyer gets two clients for one payment.
func TestShopOrderIsClaimedOnce(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	order, err := svc.CreateOrder(5252, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	claimed, err := svc.ClaimOrder(order.Id, "tg5252-first")
	if err != nil || !claimed {
		t.Fatalf("first claim = %v, %v; want true, nil", claimed, err)
	}
	claimed, err = svc.ClaimOrder(order.Id, "tg5252-second")
	if err != nil {
		t.Fatalf("second claim: %v", err)
	}
	if claimed {
		t.Fatal("a second approve claimed an order that was already approved")
	}
	got, err := svc.GetOrder(order.Id)
	if err != nil || got.Status != "processing" || got.Email != "" {
		t.Fatalf("claimed order = %#v, %v; want processing without a delivered email", got, err)
	}
	if _, err := svc.CreateOrder(5252, DefaultShopPlans()[0], []int{1}); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("new order while processing = %v; want ErrShopOrderPending", err)
	}
	encoded, err := json.Marshal(got)
	if err != nil || got.DeliverySubID == "" || strings.Contains(string(encoded), got.DeliverySubID) {
		t.Fatalf("order JSON exposed or failed to reserve the subscription token: %v", err)
	}
}

func TestShopStaleClaimCannotReplaceReservedIdentity(t *testing.T) {
	setupBulkDB(t)
	svc := &ShopService{}
	order, err := svc.CreateOrder(9090, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	read, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	var intercepted atomic.Bool
	const callback = "test:pause-shop-claim-after-read"
	if err := database.GetDB().Callback().Query().After("gorm:query").Register(callback, func(tx *gorm.DB) {
		if _, ok := tx.Statement.Dest.(*model.ShopOrder); ok && tx.Error == nil && intercepted.CompareAndSwap(false, true) {
			close(read)
			<-resume
		}
	}); err != nil {
		t.Fatalf("register callback: %v", err)
	}
	t.Cleanup(func() { _ = database.GetDB().Callback().Query().Remove(callback) })
	type claimResult struct {
		claimed bool
		err     error
	}
	done := make(chan claimResult, 1)
	go func() {
		claimed, err := svc.ClaimOrder(order.Id, "stale-email")
		done <- claimResult{claimed, err}
	}()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("stale claimant did not read the order")
	}
	claimed, err := svc.ClaimOrder(order.Id, "winner-email")
	if err != nil || !claimed {
		t.Fatalf("first claim = %t, %v", claimed, err)
	}
	if err := svc.ReopenOrder(order.Id); err != nil {
		t.Fatalf("reopen failed delivery: %v", err)
	}
	release()
	select {
	case result := <-done:
		if result.err != nil || result.claimed {
			t.Fatalf("stale claim = %t, %v; want refused", result.claimed, result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stale claimant did not finish")
	}
	got, err := svc.GetOrder(order.Id)
	if err != nil || got.Status != model.ShopOrderPending || got.DeliveryEmail != "winner-email" {
		t.Fatalf("order reservation was overwritten: %#v, %v", got, err)
	}
}
