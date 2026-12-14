package service

import (
	"errors"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// ShopReminderTarget is one delivered config the reminder loop may warn about,
// with the limits read fresh so a renewal that already extended it is skipped.
type ShopReminderTarget struct {
	Email      string
	TgUserID   int64
	TotalGB    int64
	UsedBytes  int64
	ExpiryTime int64
}

// ReminderTargets lists the delivered configs of the shop: every approved order
// carries its client's email, so the loop never warns about a config the shop
// did not sell. A config that was deleted or has no owner is skipped.
func (s *ShopService) ReminderTargets() ([]ShopReminderTarget, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	emails := make([]string, 0)
	if err := db.Model(&model.ShopOrder{}).
		Where("status = ? AND email <> ''", model.ShopOrderApproved).
		Distinct().
		Pluck("email", &emails).Error; err != nil {
		return nil, err
	}
	clientService := ClientService{}
	targets := make([]ShopReminderTarget, 0, len(emails))
	for _, email := range emails {
		record, err := clientService.GetRecordByEmail(nil, email)
		if err != nil {
			if database.IsNotFound(err) {
				continue
			}
			return nil, err
		}
		if record.TgID <= 0 {
			continue
		}
		used, err := shopClientUsedBytes(email)
		if err != nil {
			return nil, err
		}
		targets = append(targets, ShopReminderTarget{
			Email:      email,
			TgUserID:   record.TgID,
			TotalGB:    record.TotalGB,
			UsedBytes:  used,
			ExpiryTime: record.ExpiryTime,
		})
	}
	return targets, nil
}

// ClaimShopReminder reserves one notice. The unique index makes the claim
// one-shot per (email, kind, signature): the loop that claimed it sends, and a
// second tick or a second panel instance sends nothing.
func (s *ShopService) ClaimShopReminder(email, kind, signature string) (bool, error) {
	if email == "" || kind == "" || signature == "" {
		return false, nil
	}
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	err := db.Create(&model.ShopReminder{
		Email:     email,
		Kind:      kind,
		Signature: signature,
	}).Error
	if err != nil {
		if isShopDuplicateKey(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Reminder kinds, named in the table so the two thresholds never collide.
const (
	ShopReminderTraffic = "traffic"
	ShopReminderExpiry  = "expiry"
)
