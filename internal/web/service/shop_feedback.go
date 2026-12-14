package service

import (
	"errors"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// Feedback is the shop's one question after a delivery: how did it go? The
// answer is a single tap. Asking is claimed per order, so a restart or a second
// process cannot ask twice, and the answer is stored once, only by its buyer.

// ClaimFeedbackPrompts returns the delivered orders due their question, each
// claimed for this caller. The claim is a compare-and-swap on feedback_asked_at,
// so the caller that wins the row is the only one that sends.
func (s *ShopService) ClaimFeedbackPrompts(now time.Time) ([]model.ShopOrder, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.FeedbackEnable || cfg.FeedbackDelayHours <= 0 {
		return nil, nil
	}
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	// A delivered order is stamped when it is claimed, so updated_at is the
	// delivery moment the delay is measured from.
	cutoff := now.Add(-time.Duration(cfg.FeedbackDelayHours) * time.Hour).UnixMilli()
	due := make([]model.ShopOrder, 0)
	if err := db.Where("status = ? AND feedback_asked_at = 0 AND updated_at < ?",
		model.ShopOrderApproved, cutoff).Order("id ASC").Find(&due).Error; err != nil {
		return nil, err
	}
	claimed := make([]model.ShopOrder, 0, len(due))
	for _, order := range due {
		res := db.Model(&model.ShopOrder{}).
			Where("id = ? AND status = ? AND feedback_asked_at = 0", order.Id, model.ShopOrderApproved).
			Update("feedback_asked_at", now.UnixMilli())
		if res.Error != nil {
			return claimed, res.Error
		}
		if res.RowsAffected == 1 {
			claimed = append(claimed, order)
		}
	}
	return claimed, nil
}

// RateShopOrder records the buyer's answer on a delivered order. Only the buyer
// who paid may answer and only once, so a forwarded button cannot speak for them
// and a second tap does not rewrite the verdict.
func (s *ShopService) RateShopOrder(id int, tgUserID int64, rating string) (bool, error) {
	if rating != model.ShopFeedbackUp && rating != model.ShopFeedbackDown {
		return false, ErrShopFeedbackRating
	}
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopOrder{}).
		Where("id = ? AND tg_user_id = ? AND status = ? AND feedback_rating = ''",
			id, tgUserID, model.ShopOrderApproved).
		Update("feedback_rating", rating)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}
