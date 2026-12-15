package service

import (
	"errors"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"

	"gorm.io/gorm"
)

// ShopReferralStats is what an inviter sees on their own invite screen: how many
// buyers joined through the link, how many of them paid out, and the total the
// programme has credited to them so far.
type ShopReferralStats struct {
	Invited  int   `json:"invited"`
	Credited int   `json:"credited"`
	Earned   int64 `json:"earned"`
}

// ShopReferralPayout describes a reward that an approval just paid, so the bot
// can tell the inviter without re-reading the ledger.
type ShopReferralPayout struct {
	ReferrerID int64 `json:"referrerId"`
	NewUserID  int64 `json:"newUserId"`
	Reward     int64 `json:"reward"`
	Bonus      int64 `json:"bonus"`
}

// RecordReferral binds a new buyer to the account whose link they opened. It is
// idempotent: a second tap, or a buyer who already bought something, changes
// nothing. Only an inviter who has bought something can earn, which keeps a ring
// of empty accounts from minting balance.
func (s *ShopService) RecordReferral(newUserID, referrerID int64) error {
	if newUserID <= 0 || referrerID <= 0 {
		return ErrShopReferralOff
	}
	if newUserID == referrerID {
		return ErrShopReferralSelf
	}
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return err
	}
	if !cfg.ReferralEnable {
		return ErrShopReferralOff
	}
	if blocked, err := s.IsBuyerBlocked(newUserID); err != nil {
		return err
	} else if blocked {
		return ErrShopBuyerBlocked
	}
	if blocked, err := s.IsBuyerBlocked(referrerID); err != nil {
		return err
	} else if blocked {
		return ErrShopBuyerBlocked
	}
	// A buyer who already bought is past the moment a referral can pay out.
	var bought int64
	if err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status = ?", newUserID, model.ShopOrderApproved).
		Count(&bought).Error; err != nil {
		return err
	}
	if bought > 0 {
		return nil
	}
	if exists, err := s.hasApprovedOrder(referrerID); err != nil {
		return err
	} else if !exists {
		return ErrShopReferralNoBuyer
	}
	existing := model.ShopReferral{}
	err = db.Where("new_user_id = ?", newUserID).First(&existing).Error
	if err == nil {
		// Already bound; the first inviter keeps the claim.
		return nil
	}
	if !database.IsNotFound(err) {
		return err
	}
	// The unique index decides a race between two links; the loser is ignored.
	err = db.Create(&model.ShopReferral{NewUserID: newUserID, ReferrerID: referrerID}).Error
	if err != nil && !isShopDuplicateKey(err) {
		return err
	}
	return nil
}

func (s *ShopService) hasApprovedOrder(tgUserID int64) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	var count int64
	err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status = ?", tgUserID, model.ShopOrderApproved).
		Count(&count).Error
	return count > 0, err
}

// isShopDuplicateKey recognises the unique-index error both SQLite and Postgres
// produce, without importing either driver.
func isShopDuplicateKey(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") || strings.Contains(msg, "duplicate key")
}

// ReferralStats reads the inviter's own numbers. Earned sums the referral lines
// of their ledger, so a manual adjustment never inflates what they earned.
func (s *ShopService) ReferralStats(tgUserID int64) (*ShopReferralStats, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	stats := &ShopReferralStats{}
	var invited, credited int64
	if err := db.Model(&model.ShopReferral{}).
		Where("referrer_id = ?", tgUserID).
		Count(&invited).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.ShopReferral{}).
		Where("referrer_id = ? AND credited = ?", tgUserID, true).
		Count(&credited).Error; err != nil {
		return nil, err
	}
	stats.Invited = int(invited)
	stats.Credited = int(credited)
	if err := db.Model(&model.ShopWalletEntry{}).
		Where("tg_user_id = ? AND kind = ?", tgUserID, model.ShopWalletReferral).
		Select("COALESCE(SUM(amount), 0)").
		Scan(&stats.Earned).Error; err != nil {
		return nil, err
	}
	return stats, nil
}

// referralRewardAmount is the inviter's reward for one approved order.
func referralRewardAmount(cfg *ShopConfig, price int64) int64 {
	if cfg == nil || price <= 0 {
		return 0
	}
	switch cfg.ReferralMode {
	case ShopReferralFixed:
		return cfg.ReferralFixed
	case ShopReferralBoth:
		return cfg.ReferralFixed + price*int64(cfg.ReferralPercent)/100
	default:
		return price * int64(cfg.ReferralPercent) / 100
	}
}

// payReferralReward credits the inviter (and the welcome bonus to the new
// buyer) once, when the invited buyer's first order is approved. The claim and
// the credits share one transaction, so a retried approval cannot pay twice.
func (s *ShopService) payReferralReward(order *model.ShopOrder) error {
	if order == nil || order.Status != model.ShopOrderApproved {
		return nil
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return err
	}
	if !cfg.ReferralEnable {
		return nil
	}
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	referral := model.ShopReferral{}
	err = db.Where("new_user_id = ? AND credited = ?", order.TgUserID, false).First(&referral).Error
	if err != nil {
		if database.IsNotFound(err) {
			return nil
		}
		return err
	}
	reward := referralRewardAmount(cfg, order.Price)
	bonus := cfg.ReferralNewUserCredit
	return db.Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&model.ShopReferral{}).
			Where("id = ? AND credited = ?", referral.Id, false).
			Updates(map[string]any{
				"credited":   true,
				"order_id":   order.Id,
				"updated_at": time.Now().UnixMilli(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			// Another approval already paid this referral; do nothing.
			return nil
		}
		if reward > 0 {
			if err := creditWalletTx(tx, referral.ReferrerID, reward, model.ShopWalletReferral, order.Id); err != nil {
				return err
			}
		}
		if bonus > 0 {
			if err := creditWalletTx(tx, order.TgUserID, bonus, model.ShopWalletReferralBonus, order.Id); err != nil {
				return err
			}
		}
		return nil
	})
}

// ReferralPayoutFor reads the reward an approved order just paid, so the bot can
// notify the inviter. It returns nil when the order paid no referral.
func (s *ShopService) ReferralPayoutFor(order *model.ShopOrder) (*ShopReferralPayout, error) {
	if order == nil {
		return nil, nil
	}
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	referral := model.ShopReferral{}
	err := db.Where("order_id = ? AND credited = ?", order.Id, true).First(&referral).Error
	if err != nil {
		if database.IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	payout := &ShopReferralPayout{
		ReferrerID: referral.ReferrerID,
		NewUserID:  referral.NewUserID,
		Reward:     referralRewardAmount(cfg, order.Price),
		Bonus:      cfg.ReferralNewUserCredit,
	}
	if payout.Reward <= 0 && payout.Bonus <= 0 {
		return nil, nil
	}
	return payout, nil
}

// CreditReferralReward is the entry point the order approval uses; it logs a
// failure instead of undoing a delivered config, because the client is already in
// the buyer's hands.
func (s *ShopService) CreditReferralReward(order *model.ShopOrder) {
	if err := s.payReferralReward(order); err != nil {
		logger.Warning("shop: cannot pay the referral reward for order", order.Id, ":", err)
	}
}
