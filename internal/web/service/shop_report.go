package service

import (
	"database/sql"
	"errors"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// ShopDailyReport is the summary the admins receive once a day. The sales figures
// count the last 24 hours by order creation, and the queue figures are what is
// waiting right now, because that is what an owner has to act on.
type ShopDailyReport struct {
	Orders   int64 `json:"orders"`
	Approved int64 `json:"approved"`
	Revenue  int64 `json:"revenue"`
	Awaiting int64 `json:"awaiting"`
	Pending  int64 `json:"pending"`
	Topups   int64 `json:"topups"`
	LowStock int   `json:"lowStock"`
}

// DailyReport summarises the shop for the admins. A missing database is an
// error, because a zeroed report would read as a dead shop.
func (s *ShopService) DailyReport(now time.Time) (*ShopDailyReport, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	since := now.Add(-24 * time.Hour).UnixMilli()
	report := &ShopDailyReport{}
	if err := db.Model(&model.ShopOrder{}).
		Where("created_at >= ?", since).
		Count(&report.Orders).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.ShopOrder{}).
		Where("created_at >= ? AND status = ?", since, model.ShopOrderApproved).
		Count(&report.Approved).Error; err != nil {
		return nil, err
	}
	var revenue sql.NullInt64
	if err := db.Model(&model.ShopOrder{}).
		Where("created_at >= ? AND status = ?", since, model.ShopOrderApproved).
		Select("COALESCE(SUM(price), 0)").
		Row().Scan(&revenue); err != nil {
		return nil, err
	}
	report.Revenue = revenue.Int64
	if err := db.Model(&model.ShopOrder{}).
		Where("status = ?", model.ShopOrderAwaitingReceipt).
		Count(&report.Awaiting).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.ShopOrder{}).
		Where("status = ?", model.ShopOrderPending).
		Count(&report.Pending).Error; err != nil {
		return nil, err
	}
	if err := db.Model(&model.ShopTopup{}).
		Where("status = ?", model.ShopOrderPending).
		Count(&report.Topups).Error; err != nil {
		return nil, err
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	// Low stock is only meaningful once the admin has set a threshold; a shop
	// that never set one hears nothing rather than a wall of zeroes.
	if cfg.LowStockThreshold > 0 {
		counts, err := s.PlanCounts()
		if err != nil {
			return nil, err
		}
		for _, plan := range cfg.Plans {
			if plan.Limited() && counts.RemainingOf(plan) <= cfg.LowStockThreshold {
				report.LowStock++
			}
		}
	}
	return report, nil
}

// ClaimDailyReport reserves today's report at the configured hour and reports
// whether this caller owns the send. The claim is a compare-and-swap on the last
// send, so a restart, an hourly tick and a second panel process cannot repeat it,
// and a bot that was down at the hour catches up the same day.
func (s *ShopService) ClaimDailyReport(now time.Time) (bool, error) {
	cfg, err := s.GetConfig()
	if err != nil || !cfg.ReportEnable {
		return false, err
	}
	if now.Hour() < cfg.ReportHour {
		return false, nil
	}
	if cfg.ReportLastAt > 0 {
		last := time.UnixMilli(cfg.ReportLastAt)
		if last.Year() == now.Year() && last.YearDay() == now.YearDay() {
			return false, nil
		}
	}
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopConfig{}).
		Where("id = ? AND report_last_at = ?", shopConfigRowID, cfg.ReportLastAt).
		Update("report_last_at", now.UnixMilli())
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}
