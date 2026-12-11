package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// ShopService stores the bot shop's settings and the orders customers place.
type ShopService struct{}

// ShopPlan is one priced package the bot offers.
type ShopPlan struct {
	Id        string `json:"id"`
	TrafficGB int64  `json:"trafficGb"`
	Days      int    `json:"days"`
	Price     int64  `json:"price"`
}

// ShopConfig is the shop's settings with its plans decoded.
type ShopConfig struct {
	Enable     bool
	CardNumber string
	CardHolder string
	InboundId  int
	Plans      []ShopPlan
}

const shopConfigRowID = 1

// ErrShopOrderPending stops a buyer from stacking unpaid orders.
var ErrShopOrderPending = errors.New("a shop order is already pending for this user")

// shopOrderMu makes the pending check and the insert one step: two taps that
// arrive together must not both pass the check.
var shopOrderMu sync.Mutex

// DefaultShopPlans are offered until an admin edits the plans JSON.
func DefaultShopPlans() []ShopPlan {
	return []ShopPlan{
		{Id: "30gb-30d", TrafficGB: 30, Days: 30, Price: 120000},
		{Id: "60gb-30d", TrafficGB: 60, Days: 30, Price: 200000},
		{Id: "100gb-60d", TrafficGB: 100, Days: 60, Price: 350000},
	}
}

// GetConfig returns the stored settings, or the disabled default on a fresh panel.
func (s *ShopService) GetConfig() (*ShopConfig, error) {
	cfg := &ShopConfig{Plans: DefaultShopPlans()}
	db := database.GetDB()
	if db == nil {
		return cfg, nil
	}
	row := model.ShopConfig{}
	err := db.First(&row, "id = ?", shopConfigRowID).Error
	if err != nil {
		if database.IsNotFound(err) {
			return cfg, nil
		}
		return nil, err
	}
	cfg.Enable = row.Enable
	cfg.CardNumber = row.CardNumber
	cfg.CardHolder = row.CardHolder
	cfg.InboundId = row.InboundId
	if strings.TrimSpace(row.Plans) != "" {
		var plans []ShopPlan
		if err := json.Unmarshal([]byte(row.Plans), &plans); err == nil && len(plans) > 0 {
			cfg.Plans = plans
		}
	}
	return cfg, nil
}

// SaveConfig writes the single settings row, creating it on first save.
func (s *ShopService) SaveConfig(cfg *ShopConfig) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	plans, err := json.Marshal(cfg.Plans)
	if err != nil {
		return err
	}
	// FirstOrCreate + Assign is the upsert: Save alone would UPDATE zero rows
	// on a fresh panel and silently never store the settings.
	row := model.ShopConfig{Id: shopConfigRowID}
	return db.Where("id = ?", shopConfigRowID).
		Assign(model.ShopConfig{
			Enable:     cfg.Enable,
			CardNumber: cfg.CardNumber,
			CardHolder: cfg.CardHolder,
			InboundId:  cfg.InboundId,
			Plans:      string(plans),
		}).FirstOrCreate(&row).Error
}

// FindPlan resolves a plan by its id, so a callback cannot name a price of its own.
func (s *ShopService) FindPlan(cfg *ShopConfig, id string) (ShopPlan, bool) {
	for _, plan := range cfg.Plans {
		if plan.Id == id {
			return plan, true
		}
	}
	return ShopPlan{}, false
}

// CreateOrder records one pending order for a buyer.
func (s *ShopService) CreateOrder(tgUserID int64, plan ShopPlan, inboundId int) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()
	var pending int64
	err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status = ?", tgUserID, model.ShopOrderPending).
		Count(&pending).Error
	if err != nil {
		return nil, err
	}
	if pending > 0 {
		return nil, ErrShopOrderPending
	}
	order := &model.ShopOrder{
		TgUserID:  tgUserID,
		PlanId:    plan.Id,
		PlanTitle: fmt.Sprintf("%dGB/%dd", plan.TrafficGB, plan.Days),
		TrafficGB: plan.TrafficGB,
		Days:      plan.Days,
		Price:     plan.Price,
		InboundId: inboundId,
		Status:    model.ShopOrderPending,
	}
	if err := db.Create(order).Error; err != nil {
		return nil, err
	}
	return order, nil
}

// GetOrder reads one order; a missing row is an error, not an empty order.
func (s *ShopService) GetOrder(id int) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	order := model.ShopOrder{}
	if err := db.First(&order, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// PendingOrders lists the orders waiting for an admin.
func (s *ShopService) PendingOrders() ([]model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	orders := make([]model.ShopOrder, 0)
	err := db.Where("status = ?", model.ShopOrderPending).Order("id").Find(&orders).Error
	return orders, err
}

// OrdersOfUser lists a buyer's own orders, newest first.
func (s *ShopService) OrdersOfUser(tgUserID int64, limit int) ([]model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	orders := make([]model.ShopOrder, 0)
	err := db.Where("tg_user_id = ?", tgUserID).Order("id DESC").Limit(limit).Find(&orders).Error
	return orders, err
}

// ClaimOrder moves a pending order to approved in one statement, so two admins
// tapping approve cannot create the client twice.
func (s *ShopService) ClaimOrder(id int, email string) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopOrder{}).
		Where("id = ? AND status = ?", id, model.ShopOrderPending).
		Updates(map[string]any{
			"status":     model.ShopOrderApproved,
			"email":      email,
			"updated_at": time.Now().UnixMilli(),
		})
	return res.RowsAffected == 1, res.Error
}

// ReopenOrder returns a claimed order to the pending list after a failed delivery.
func (s *ShopService) ReopenOrder(id int) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	return db.Model(&model.ShopOrder{}).
		Where("id = ? AND status = ?", id, model.ShopOrderApproved).
		Updates(map[string]any{
			"status":     model.ShopOrderPending,
			"email":      "",
			"updated_at": time.Now().UnixMilli(),
		}).Error
}

// RejectOrder cancels a pending order; it refuses one already handled.
func (s *ShopService) RejectOrder(id int) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopOrder{}).
		Where("id = ? AND status = ?", id, model.ShopOrderPending).
		Updates(map[string]any{
			"status":     model.ShopOrderRejected,
			"updated_at": time.Now().UnixMilli(),
		})
	return res.RowsAffected == 1, res.Error
}
