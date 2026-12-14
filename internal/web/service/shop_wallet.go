package service

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// The wallet is the shop's prepaid balance. A buyer charges it with a
// card-to-card transfer (the same receipt an order takes), an admin approves the
// receipt once, and from then on the buyer can pay orders without waiting.
//
// Money only ever moves inside a transaction that also writes a ledger entry, so
// the balance and its history cannot disagree; a rejected wallet order refunds
// itself and an approved one pays cashback, both through this file.

var (
	// ErrShopWalletDisabled says the admin has not opened the wallet.
	ErrShopWalletDisabled = errors.New("the shop wallet is disabled")
	// ErrShopInsufficientBalance says the buyer cannot afford the order.
	ErrShopInsufficientBalance = errors.New("the shop wallet balance is too low")
	// ErrShopTopupOpen says the buyer already has a top-up waiting on them or an
	// admin; one open request at a time keeps a photo's owner unambiguous.
	ErrShopTopupOpen = errors.New("the shop wallet already has an open top-up")
	// ErrShopTopupAmount says the requested amount is not a wallet top-up.
	ErrShopTopupAmount = errors.New("the wallet top-up amount is out of range")
	// ErrShopTopupNotPending says the top-up was already approved or rejected.
	ErrShopTopupNotPending = errors.New("the shop top-up is not pending")
)

// shopMaxTopup caps one charge request, matching the panel form.
const shopMaxTopup = 10_000_000_000

// normalizeShopTopupPresets drops non-positive and repeated quick amounts,
// keeping the order the admin typed so the buttons read as entered.
func normalizeShopTopupPresets(amounts []int64) []int64 {
	out := make([]int64, 0, len(amounts))
	seen := map[int64]bool{}
	for _, amount := range amounts {
		if amount <= 0 || seen[amount] {
			continue
		}
		seen[amount] = true
		out = append(out, amount)
	}
	return out
}

// decodeShopTopupPresets reads the stored JSON list of quick amounts.
func decodeShopTopupPresets(raw string) []int64 {
	amounts := []int64{}
	if strings.TrimSpace(raw) == "" {
		return amounts
	}
	if err := json.Unmarshal([]byte(raw), &amounts); err != nil {
		return []int64{}
	}
	return normalizeShopTopupPresets(amounts)
}

// validShopSupportLink accepts an empty link, or one Telegram can open as a URL
// button. A bare handle is refused: only the owner can add the scheme, and a
// button Telegram rejects would vanish without telling anyone.
func validShopSupportLink(link string) bool {
	if link == "" {
		return true
	}
	if len(link) > shopMaxSupportLinkLen || strings.ContainsAny(link, " \t\r\n") {
		return false
	}
	lower := strings.ToLower(link)
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "tg://")
}

// WalletBalance returns the buyer's balance, zero when the wallet was never used.
func (s *ShopService) WalletBalance(tgUserID int64) (int64, error) {
	db := database.GetDB()
	if db == nil {
		return 0, errors.New("database is not ready")
	}
	var wallet model.ShopWallet
	err := db.First(&wallet, "tg_user_id = ?", tgUserID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return wallet.Balance, nil
}

// WalletEntries lists the newest ledger lines, so a buyer can see where the
// balance came from.
func (s *ShopService) WalletEntries(tgUserID int64, limit int) ([]model.ShopWalletEntry, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	entries := make([]model.ShopWalletEntry, 0, limit)
	err := db.Where("tg_user_id = ?", tgUserID).Order("id DESC").Limit(limit).Find(&entries).Error
	return entries, err
}

// CreditWallet adds money to a buyer's balance and records why.
func (s *ShopService) CreditWallet(tgUserID, amount int64, kind string, refID int) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	if amount <= 0 {
		return nil
	}
	return db.Transaction(func(tx *gorm.DB) error {
		return creditWalletTx(tx, tgUserID, amount, kind, refID)
	})
}

// creditWalletTx is the only way money enters a wallet: one balance update and
// one ledger line, or neither.
func creditWalletTx(tx *gorm.DB, tgUserID, amount int64, kind string, refID int) error {
	if amount <= 0 {
		return nil
	}
	err := tx.Exec(
		"UPDATE shop_wallets SET balance = balance + ?, updated_at = ? WHERE tg_user_id = ?",
		amount, time.Now().UnixMilli(), tgUserID).Error
	if err != nil {
		return err
	}
	// SQLite reports no rows changed for an UPDATE whose values already matched,
	// so the row is created here when the balance update found none.
	var exists int64
	if err := tx.Model(&model.ShopWallet{}).Where("tg_user_id = ?", tgUserID).Count(&exists).Error; err != nil {
		return err
	}
	if exists == 0 {
		if err := tx.Create(&model.ShopWallet{TgUserID: tgUserID, Balance: amount}).Error; err != nil {
			return err
		}
	}
	return tx.Create(&model.ShopWalletEntry{
		TgUserID: tgUserID,
		Amount:   amount,
		Kind:     kind,
		RefId:    refID,
	}).Error
}

// debitWalletTx takes money out, but only when the balance covers it: the guard
// lives in the UPDATE, so two orders placed together cannot overdraw.
func debitWalletTx(tx *gorm.DB, tgUserID, amount int64, kind string, refID int) error {
	res := tx.Exec(
		"UPDATE shop_wallets SET balance = balance - ?, updated_at = ? WHERE tg_user_id = ? AND balance >= ?",
		amount, time.Now().UnixMilli(), tgUserID, amount)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrShopInsufficientBalance
	}
	return tx.Create(&model.ShopWalletEntry{
		TgUserID: tgUserID,
		Amount:   -amount,
		Kind:     kind,
		RefId:    refID,
	}).Error
}

// CreateTopup opens a charge request. The buyer then sends the receipt photo;
// nothing is credited until an admin approves it.
func (s *ShopService) CreateTopup(tgUserID, amount int64) (*model.ShopTopup, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.WalletEnable {
		return nil, ErrShopWalletDisabled
	}
	if amount <= 0 || amount > shopMaxTopup || amount < cfg.MinTopup {
		return nil, ErrShopTopupAmount
	}
	if blocked, err := s.IsBuyerBlocked(tgUserID); err != nil {
		return nil, err
	} else if blocked {
		return nil, ErrShopBuyerBlocked
	}
	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()
	topup := model.ShopTopup{}
	err = db.Where("tg_user_id = ? AND status IN ?", tgUserID,
		[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Order("id DESC").First(&topup).Error
	if err == nil {
		return nil, ErrShopTopupOpen
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	// A photo completes whichever request is open, so a top-up and an unpaid
	// order cannot both wait on the same buyer.
	var unpaid int64
	if err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status = ?", tgUserID, model.ShopOrderAwaitingReceipt).
		Count(&unpaid).Error; err != nil {
		return nil, err
	}
	if unpaid > 0 {
		return nil, ErrShopOrderPending
	}
	created := &model.ShopTopup{
		TgUserID: tgUserID,
		Amount:   amount,
		Status:   model.ShopOrderAwaitingReceipt,
	}
	if err := db.Create(created).Error; err != nil {
		return nil, err
	}
	return created, nil
}

// OpenTopup returns the buyer's top-up that still waits on them or an admin.
func (s *ShopService) OpenTopup(tgUserID int64) (*model.ShopTopup, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	topup := model.ShopTopup{}
	err := db.Where("tg_user_id = ? AND status IN ?", tgUserID,
		[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Order("id DESC").First(&topup).Error
	if err != nil {
		return nil, err
	}
	return &topup, nil
}

// AttachTopupReceipt stores the transfer photo and hands the request to the
// admins; the status guard makes a retried upload harmless.
func (s *ShopService) AttachTopupReceipt(id int, fileID string) (*model.ShopTopup, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopTopup{}).
		Where("id = ? AND status = ?", id, model.ShopOrderAwaitingReceipt).
		Updates(map[string]any{
			"status":          model.ShopOrderPending,
			"receipt_file_id": fileID,
			"updated_at":      time.Now().UnixMilli(),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrShopTopupNotPending
	}
	return s.GetTopup(id)
}

// CancelTopup withdraws a request the buyer never paid, so they are not stuck.
func (s *ShopService) CancelTopup(id int) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopTopup{}).
		Where("id = ? AND status = ?", id, model.ShopOrderAwaitingReceipt).
		Updates(map[string]any{
			"status":     model.ShopOrderRejected,
			"updated_at": time.Now().UnixMilli(),
		})
	return res.RowsAffected == 1, res.Error
}

// GetTopup reads one request.
func (s *ShopService) GetTopup(id int) (*model.ShopTopup, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	topup := model.ShopTopup{}
	if err := db.First(&topup, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &topup, nil
}

// ApproveTopup credits the wallet exactly once: the status change, the credit
// and any deposit bonus share a transaction, so a double tap cannot double the
// money.
func (s *ShopService) ApproveTopup(id int) (*model.ShopTopup, int64, error) {
	db := database.GetDB()
	if db == nil {
		return nil, 0, errors.New("database is not ready")
	}
	// The amount is fixed by the request, so the bonus can be worked out before
	// the transaction that pays it.
	pending, err := s.GetTopup(id)
	if err != nil {
		return nil, 0, err
	}
	bonus := int64(0)
	if cfg, cfgErr := s.GetConfig(); cfgErr == nil {
		bonus = topupBonusAmount(cfg, pending.Amount)
	}
	var balance int64
	err = db.Transaction(func(tx *gorm.DB) error {
		topup := model.ShopTopup{}
		if err := tx.First(&topup, "id = ?", id).Error; err != nil {
			return err
		}
		if topup.Status != model.ShopOrderPending {
			return ErrShopTopupNotPending
		}
		res := tx.Model(&model.ShopTopup{}).
			Where("id = ? AND status = ?", id, model.ShopOrderPending).
			Updates(map[string]any{
				"status":     model.ShopOrderApproved,
				"bonus":      bonus,
				"updated_at": time.Now().UnixMilli(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return ErrShopTopupNotPending
		}
		if err := creditWalletTx(tx, topup.TgUserID, topup.Amount, model.ShopWalletTopup, topup.Id); err != nil {
			return err
		}
		// The bonus is a second ledger entry, so the buyer's history shows the
		// deposit and the gift apart and a refund of one leaves the other alone.
		if bonus > 0 {
			if err := creditWalletTx(tx, topup.TgUserID, bonus, model.ShopWalletTopupBonus, topup.Id); err != nil {
				return err
			}
		}
		var wallet model.ShopWallet
		if err := tx.First(&wallet, "tg_user_id = ?", topup.TgUserID).Error; err != nil {
			return err
		}
		balance = wallet.Balance
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	topup, err := s.GetTopup(id)
	if err != nil {
		return nil, 0, err
	}
	return topup, balance, nil
}

// topupBonusAmount is the extra balance an approved deposit earns: a share of
// the amount once it reaches the minimum, capped at the configured maximum. A
// zero percent, a deposit below the minimum or a nonsense setting pays nothing.
func topupBonusAmount(cfg *ShopConfig, amount int64) int64 {
	if cfg == nil || cfg.TopupBonusPercent <= 0 || amount <= 0 {
		return 0
	}
	if cfg.TopupBonusMin > 0 && amount < cfg.TopupBonusMin {
		return 0
	}
	bonus := amount * int64(cfg.TopupBonusPercent) / 100
	if bonus <= 0 {
		return 0
	}
	if cfg.TopupBonusMax > 0 && bonus > cfg.TopupBonusMax {
		bonus = cfg.TopupBonusMax
	}
	return bonus
}

// RejectTopup refuses a request without moving money.
func (s *ShopService) RejectTopup(id int) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopTopup{}).
		Where("id = ? AND status = ?", id, model.ShopOrderPending).
		Updates(map[string]any{
			"status":     model.ShopOrderRejected,
			"updated_at": time.Now().UnixMilli(),
		})
	return res.RowsAffected == 1, res.Error
}

// PendingTopups is the admin queue of charge requests with a receipt.
func (s *ShopService) PendingTopups() ([]model.ShopTopup, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	topups := make([]model.ShopTopup, 0)
	err := db.Where("status = ?", model.ShopOrderPending).Order("id ASC").Find(&topups).Error
	return topups, err
}

// AllTopups lists the newest requests for the panel's wallet card.
func (s *ShopService) AllTopups(limit int) ([]model.ShopTopup, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	topups := make([]model.ShopTopup, 0, limit)
	err := db.Order("id DESC").Limit(limit).Find(&topups).Error
	return topups, err
}

// PayOrderFromWallet buys a plan with the balance.
func (s *ShopService) PayOrderFromWallet(tgUserID int64, plan ShopPlan, inboundIds []int) (*model.ShopOrder, error) {
	return s.PayOrderFromWalletWithDiscount(tgUserID, plan, inboundIds, "")
}

// PayOrderFromWalletWithDiscount buys a plan with the balance, applying a coupon
// when the buyer typed one. The debit, the ledger line, the order and the coupon
// use share one transaction, so a failure leaves no half-paid order.
func (s *ShopService) PayOrderFromWalletWithDiscount(tgUserID int64, plan ShopPlan, inboundIds []int, code string) (*model.ShopOrder, error) {
	return s.payOrderFromWallet(tgUserID, plan, inboundIds, code, "")
}

// payOrderFromWallet is the shared body; a non-empty renewOf marks the order as a
// renewal of that delivered client.
func (s *ShopService) payOrderFromWallet(tgUserID int64, plan ShopPlan, inboundIds []int, code, renewOf string) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.WalletEnable {
		return nil, ErrShopWalletDisabled
	}
	if plan.Price <= 0 {
		return nil, errors.New("the plan has no price")
	}
	if blocked, err := s.IsBuyerBlocked(tgUserID); err != nil {
		return nil, err
	} else if blocked {
		return nil, ErrShopBuyerBlocked
	}
	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()

	var open int64
	err = db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status IN ?", tgUserID,
			[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Count(&open).Error
	if err != nil {
		return nil, err
	}
	if open > 0 {
		return nil, ErrShopOrderPending
	}
	if err := s.checkStock(plan); err != nil {
		return nil, err
	}
	if err := s.checkBuyerLimit(tgUserID, plan); err != nil {
		return nil, err
	}
	quote, err := s.QuoteDiscount(tgUserID, plan, code)
	if err != nil {
		return nil, err
	}
	if quote.Final <= 0 {
		return nil, errors.New("the plan has no price")
	}
	inboundIds = normalizeInboundIDs(inboundIds)
	firstInbound := 0
	if len(inboundIds) > 0 {
		firstInbound = inboundIds[0]
	}
	inboundIdsJSON, _ := json.Marshal(inboundIds)

	order := &model.ShopOrder{}
	err = db.Transaction(func(tx *gorm.DB) error {
		created := &model.ShopOrder{
			TgUserID:       tgUserID,
			PlanId:         plan.Id,
			PlanTitle:      plan.Title(),
			TrafficGB:      plan.TrafficGB,
			Days:           plan.Days,
			Price:          quote.Final,
			OriginalPrice:  plan.Price,
			DiscountCode:   quote.Code,
			DiscountAmount: quote.Amount,
			InboundId:      firstInbound,
			InboundIds:     string(inboundIdsJSON),
			Status:         model.ShopOrderPending,
			PaidFromWallet: true,
			RenewOf:        renewOf,
		}
		if err := tx.Create(created).Error; err != nil {
			return err
		}
		if err := debitWalletTx(tx, tgUserID, quote.Final, model.ShopWalletOrder, created.Id); err != nil {
			return err
		}
		if err := claimDiscountTx(tx, quote.Code); err != nil {
			return err
		}
		*order = *created
		return nil
	})
	if err != nil {
		return nil, err
	}
	return order, nil
}

// WalletSummary is the buyer's balance with its recent history.
type WalletSummary struct {
	Balance int64                   `json:"balance"`
	Entries []model.ShopWalletEntry `json:"entries"`
}

// Summary reads the balance and the newest ledger lines in one call.
func (s *ShopService) Summary(tgUserID int64) (*WalletSummary, error) {
	balance, err := s.WalletBalance(tgUserID)
	if err != nil {
		return nil, err
	}
	entries, err := s.WalletEntries(tgUserID, 10)
	if err != nil {
		return nil, err
	}
	return &WalletSummary{Balance: balance, Entries: entries}, nil
}
