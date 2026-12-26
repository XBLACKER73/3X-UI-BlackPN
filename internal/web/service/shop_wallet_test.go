package service

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/dbtest"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// seedWalletShop opens a wallet-enabled shop with a minimum charge.
func seedWalletShop(t *testing.T, minTopup int64, cashback int) {
	t.Helper()
	svc := &ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.WalletEnable = true
	settings.MinTopup = minTopup
	settings.CashbackPercent = cashback
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// Money only enters the wallet when an admin approves the receipt, and a second
// approval must not pay twice.
func TestWalletTopupCreditsExactlyOnce(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 50_000, 0)
	svc := &ShopService{}

	topup, err := svc.CreateTopup(9001, 200_000)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}
	if topup.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("status = %q, want %q", topup.Status, model.ShopOrderAwaitingReceipt)
	}
	// An unpaid request must not move money.
	if balance, _ := svc.WalletBalance(9001); balance != 0 {
		t.Fatalf("balance before the receipt = %d, want 0", balance)
	}

	pending, err := svc.AttachTopupReceipt(topup.Id, "photo-1")
	if err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	if pending.Status != model.ShopOrderPending {
		t.Fatalf("status after receipt = %q, want %q", pending.Status, model.ShopOrderPending)
	}
	// The receipt cannot be attached twice, so the admin queue cannot double.
	if _, err := svc.AttachTopupReceipt(topup.Id, "photo-2"); !errors.Is(err, ErrShopTopupNotPending) {
		t.Fatalf("second receipt err = %v, want ErrShopTopupNotPending", err)
	}

	approved, balance, err := svc.ApproveTopup(topup.Id)
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if approved.Status != model.ShopOrderApproved {
		t.Fatalf("status after approval = %q", approved.Status)
	}
	if balance != 200_000 {
		t.Fatalf("balance after approval = %d, want 200000", balance)
	}
	if _, _, err := svc.ApproveTopup(topup.Id); !errors.Is(err, ErrShopTopupNotPending) {
		t.Fatalf("second approval err = %v, want ErrShopTopupNotPending", err)
	}
	if got, _ := svc.WalletBalance(9001); got != 200_000 {
		t.Fatalf("balance after a double tap = %d, want 200000", got)
	}

	entries, err := svc.WalletEntries(9001, 10)
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	if len(entries) != 1 || entries[0].Amount != 200_000 || entries[0].Kind != model.ShopWalletTopup {
		t.Fatalf("ledger = %#v, want one top-up line of 200000", entries)
	}
}

// A rejected request credits nothing, and the buyer may open another one.
func TestWalletRejectedTopupMovesNoMoney(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}

	topup, err := svc.CreateTopup(9002, 150_000)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}
	if _, err := svc.AttachTopupReceipt(topup.Id, "photo"); err != nil {
		t.Fatalf("attach receipt: %v", err)
	}
	rejected, err := svc.RejectTopup(topup.Id)
	if err != nil || !rejected {
		t.Fatalf("reject = %v, %v", rejected, err)
	}
	if balance, _ := svc.WalletBalance(9002); balance != 0 {
		t.Fatalf("balance after a rejection = %d, want 0", balance)
	}
	if _, err := svc.CreateTopup(9002, 150_000); err != nil {
		t.Fatalf("a rejected request must not block the next one: %v", err)
	}
}

// The shop refuses an amount the admin never allowed, and a wallet that is off.
func TestWalletTopupHonoursTheMinimumAndTheSwitch(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	svc := &ShopService{}

	if _, err := svc.CreateTopup(9003, 100_000); !errors.Is(err, ErrShopWalletDisabled) {
		t.Fatalf("disabled wallet err = %v, want ErrShopWalletDisabled", err)
	}

	seedWalletShop(t, 100_000, 0)
	for _, amount := range []int64{0, -5, 99_999, shopMaxTopup + 1} {
		if _, err := svc.CreateTopup(9003, amount); !errors.Is(err, ErrShopTopupAmount) {
			t.Fatalf("CreateTopup(%d) err = %v, want ErrShopTopupAmount", amount, err)
		}
	}
	if _, err := svc.CreateTopup(9003, 100_000); err != nil {
		t.Fatalf("the minimum itself must be accepted: %v", err)
	}
	// One open request at a time keeps an incoming photo's owner unambiguous.
	if _, err := svc.CreateTopup(9003, 100_000); !errors.Is(err, ErrShopTopupOpen) {
		t.Fatalf("second open top-up err = %v, want ErrShopTopupOpen", err)
	}
}

// Paying from the wallet debits the balance and files the order as paid, and a
// short balance must leave both the wallet and the order list untouched.
func TestWalletPaysAnOrderFromTheBalance(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}
	plan := DefaultShopPlans()[0] // 120000

	if err := svc.CreditWallet(9004, 100_000, model.ShopWalletAdjust, 0); err != nil {
		t.Fatalf("credit: %v", err)
	}
	if _, err := svc.PayOrderFromWallet(9004, plan, []int{1}); !errors.Is(err, ErrShopInsufficientBalance) {
		t.Fatalf("short balance err = %v, want ErrShopInsufficientBalance", err)
	}
	if balance, _ := svc.WalletBalance(9004); balance != 100_000 {
		t.Fatalf("balance after a failed payment = %d, want 100000", balance)
	}
	orders, err := svc.OrdersOfUser(9004, 10)
	if err != nil {
		t.Fatalf("orders: %v", err)
	}
	if len(orders) != 0 {
		t.Fatalf("a failed payment created %d order(s), want none", len(orders))
	}

	if err := svc.CreditWallet(9004, 50_000, model.ShopWalletAdjust, 0); err != nil {
		t.Fatalf("credit: %v", err)
	}
	order, err := svc.PayOrderFromWallet(9004, plan, []int{1})
	if err != nil {
		t.Fatalf("pay from wallet: %v", err)
	}
	if !order.PaidFromWallet || order.Status != model.ShopOrderPending {
		t.Fatalf("order = %+v, want a pending order paid from the wallet", order)
	}
	if balance, _ := svc.WalletBalance(9004); balance != 30_000 {
		t.Fatalf("balance after payment = %d, want 30000", balance)
	}

	// A rejected wallet order returns the money to the buyer.
	rejected, err := svc.RejectOrder(order.Id, "")
	if err != nil || !rejected {
		t.Fatalf("reject = %v, %v", rejected, err)
	}
	if balance, _ := svc.WalletBalance(9004); balance != 150_000 {
		t.Fatalf("balance after a refund = %d, want 150000", balance)
	}
	entries, err := svc.WalletEntries(9004, 10)
	if err != nil {
		t.Fatalf("entries: %v", err)
	}
	var refunded bool
	for _, entry := range entries {
		if entry.Kind == model.ShopWalletRefund && entry.Amount == plan.Price {
			refunded = true
		}
	}
	if !refunded {
		t.Fatalf("ledger = %#v, want a refund line of %d", entries, plan.Price)
	}
}

// A top-up and an unpaid order both wait for one photo, so the shop keeps only
// one of them open.
func TestWalletAndOrderCannotBothWaitForAPhoto(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}

	if _, err := svc.CreateOrder(9005, DefaultShopPlans()[0], []int{1}); err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := svc.CreateTopup(9005, 50_000); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("top-up beside an unpaid order err = %v, want ErrShopOrderPending", err)
	}
}

// Every receipt-based order path must refuse while a top-up still waits for its
// photo, or the next photo could settle the wrong request.
func TestAwaitingTopupBlocksReceiptBasedOrders(t *testing.T) {
	t.Run("standard order", func(t *testing.T) {
		dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
		seedWalletShop(t, 0, 0)
		svc := &ShopService{}
		topup, err := svc.CreateTopup(9101, 50_000)
		if err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		if _, err := svc.CreateOrder(9101, DefaultShopPlans()[0], []int{1}); !errors.Is(err, ErrShopTopupOpen) {
			t.Fatalf("order beside an awaiting top-up err = %v, want ErrShopTopupOpen", err)
		}
		orders, err := svc.OrdersOfUser(9101, 10)
		if err != nil {
			t.Fatalf("orders: %v", err)
		}
		if len(orders) != 0 {
			t.Fatalf("orders = %#v, want none", orders)
		}
		if open, err := svc.OpenTopup(9101); err != nil || open.Id != topup.Id || open.Status != model.ShopOrderAwaitingReceipt {
			t.Fatalf("top-up after the refused order = %#v, %v; want still awaiting receipt %d", open, err, topup.Id)
		}
	})

	t.Run("payg order", func(t *testing.T) {
		svc := openPaygShop(t)
		if _, err := svc.CreateTopup(9102, 50_000); err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		if _, err := svc.CreatePaygOrderWithDiscount(9102, 10, 30, ""); !errors.Is(err, ErrShopTopupOpen) {
			t.Fatalf("payg order beside an awaiting top-up err = %v, want ErrShopTopupOpen", err)
		}
		orders, err := svc.OrdersOfUser(9102, 10)
		if err != nil {
			t.Fatalf("orders: %v", err)
		}
		if len(orders) != 0 {
			t.Fatalf("orders = %#v, want none", orders)
		}
	})

	t.Run("renewal order", func(t *testing.T) {
		dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
		plan := seedRenewShop(t)
		seedWalletShop(t, 0, 0)
		svc := &ShopService{}
		base := &model.ShopOrder{
			TgUserID: 9103, PlanId: plan.Id, PlanTitle: plan.Title(),
			TrafficGB: plan.TrafficGB, Days: plan.Days, Price: plan.Price,
			Status: model.ShopOrderApproved, Email: "tg9103-old",
		}
		if err := database.GetDB().Create(base).Error; err != nil {
			t.Fatalf("seed delivered order: %v", err)
		}
		if _, err := svc.CreateTopup(9103, 50_000); err != nil {
			t.Fatalf("create top-up: %v", err)
		}
		if _, err := svc.CreateRenewalOrder(9103, base.Id); !errors.Is(err, ErrShopTopupOpen) {
			t.Fatalf("renewal beside an awaiting top-up err = %v, want ErrShopTopupOpen", err)
		}
		orders, err := svc.OrdersOfUser(9103, 10)
		if err != nil {
			t.Fatalf("orders: %v", err)
		}
		if len(orders) != 1 || orders[0].Id != base.Id {
			t.Fatalf("orders = %#v, want only the delivered order %d", orders, base.Id)
		}
		if open, err := svc.OpenTopup(9103); err != nil || open.Status != model.ShopOrderAwaitingReceipt {
			t.Fatalf("top-up after the refused renewal = %#v, %v; want awaiting receipt", open, err)
		}
	})
}

// A top-up that already has its receipt no longer competes for the next photo,
// so a receipt-based order may start while the top-up waits for an admin.
func TestPendingTopupDoesNotBlockReceiptOrder(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}
	topup, err := svc.CreateTopup(9110, 50_000)
	if err != nil {
		t.Fatalf("create top-up: %v", err)
	}
	if _, err := svc.AttachTopupReceipt(topup.Id, "topup-photo"); err != nil {
		t.Fatalf("attach top-up receipt: %v", err)
	}
	order, err := svc.CreateOrder(9110, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("order beside a pending top-up: %v", err)
	}
	if order.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("order status = %q, want %q", order.Status, model.ShopOrderAwaitingReceipt)
	}
	if open, err := svc.OpenTopup(9110); err != nil || open.Id != topup.Id || open.Status != model.ShopOrderPending {
		t.Fatalf("top-up after opening the order = %#v, %v; want still pending %d", open, err, topup.Id)
	}
}

// Once a top-up leaves awaiting_receipt by cancellation, admin rejection or
// approval, the buyer may open a receipt-based order again.
func TestResolvedTopupAllowsANewOrder(t *testing.T) {
	cases := []struct {
		name    string
		resolve func(*ShopService, *model.ShopTopup) error
	}{
		{"canceled", func(svc *ShopService, topup *model.ShopTopup) error {
			canceled, err := svc.CancelTopup(topup.Id)
			if err == nil && !canceled {
				return errors.New("top-up was not canceled")
			}
			return err
		}},
		{"rejected", func(svc *ShopService, topup *model.ShopTopup) error {
			if _, err := svc.AttachTopupReceipt(topup.Id, "topup-photo"); err != nil {
				return err
			}
			rejected, err := svc.RejectTopup(topup.Id)
			if err == nil && !rejected {
				return errors.New("top-up was not rejected")
			}
			return err
		}},
		{"approved", func(svc *ShopService, topup *model.ShopTopup) error {
			if _, err := svc.AttachTopupReceipt(topup.Id, "topup-photo"); err != nil {
				return err
			}
			_, _, err := svc.ApproveTopup(topup.Id)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
			seedWalletShop(t, 0, 0)
			svc := &ShopService{}
			topup, err := svc.CreateTopup(9111, 50_000)
			if err != nil {
				t.Fatalf("create top-up: %v", err)
			}
			if err := tc.resolve(svc, topup); err != nil {
				t.Fatalf("resolve top-up: %v", err)
			}
			order, err := svc.CreateOrder(9111, DefaultShopPlans()[0], []int{1})
			if err != nil {
				t.Fatalf("order after resolved top-up: %v", err)
			}
			if order.Status != model.ShopOrderAwaitingReceipt {
				t.Fatalf("order status = %q, want %q", order.Status, model.ShopOrderAwaitingReceipt)
			}
		})
	}
}

// Canceling an order still waiting for its photo releases the buyer to charge
// the wallet, mirroring the order-side guard.
func TestCanceledAwaitingOrderAllowsATopup(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}
	order, err := svc.CreateOrder(9112, DefaultShopPlans()[0], []int{1})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if _, err := svc.CreateTopup(9112, 50_000); !errors.Is(err, ErrShopOrderPending) {
		t.Fatalf("top-up beside an awaiting order err = %v, want ErrShopOrderPending", err)
	}
	canceled, err := svc.CancelAwaitingOrder(order.Id)
	if err != nil || !canceled {
		t.Fatalf("cancel order = %v, %v; want true", canceled, err)
	}
	topup, err := svc.CreateTopup(9112, 50_000)
	if err != nil {
		t.Fatalf("top-up after canceling the order: %v", err)
	}
	if topup.Status != model.ShopOrderAwaitingReceipt {
		t.Fatalf("top-up status = %q, want %q", topup.Status, model.ShopOrderAwaitingReceipt)
	}
}

// The two creation paths share one lock and each checks the other, so racing
// them can never leave both an order and a top-up awaiting the same photo.
func TestConcurrentOrderAndTopupLeaveOneAwaitingRequest(t *testing.T) {
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "x-ui.db"))
	seedWalletShop(t, 0, 0)
	svc := &ShopService{}
	plan := DefaultShopPlans()[0]

	for i := range 8 {
		userID := int64(9120 + i)
		start := make(chan struct{})
		results := make(chan string, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.CreateOrder(userID, plan, []int{1})
			switch {
			case err == nil:
				results <- "order:ok"
			case errors.Is(err, ErrShopTopupOpen):
				results <- "order:topup_open"
			default:
				results <- "order:" + err.Error()
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			_, err := svc.CreateTopup(userID, 50_000)
			switch {
			case err == nil:
				results <- "topup:ok"
			case errors.Is(err, ErrShopOrderPending):
				results <- "topup:order_pending"
			default:
				results <- "topup:" + err.Error()
			}
		}()
		close(start)
		wg.Wait()
		close(results)

		successes, refused := 0, 0
		for result := range results {
			switch result {
			case "order:ok", "topup:ok":
				successes++
			case "order:topup_open", "topup:order_pending":
				refused++
			default:
				t.Fatalf("user %d: unexpected creation result %q", userID, result)
			}
		}
		if successes != 1 || refused != 1 {
			t.Fatalf("user %d: successes = %d, refused = %d; want one each", userID, successes, refused)
		}

		db := database.GetDB()
		var awaitingOrders, awaitingTopups int64
		if err := db.Model(&model.ShopOrder{}).
			Where("tg_user_id = ? AND status = ?", userID, model.ShopOrderAwaitingReceipt).
			Count(&awaitingOrders).Error; err != nil {
			t.Fatalf("user %d: count orders: %v", userID, err)
		}
		if err := db.Model(&model.ShopTopup{}).
			Where("tg_user_id = ? AND status = ?", userID, model.ShopOrderAwaitingReceipt).
			Count(&awaitingTopups).Error; err != nil {
			t.Fatalf("user %d: count top-ups: %v", userID, err)
		}
		if awaitingOrders+awaitingTopups != 1 {
			t.Fatalf("user %d: awaiting orders = %d, top-ups = %d; want exactly one total", userID, awaitingOrders, awaitingTopups)
		}
	}
}
