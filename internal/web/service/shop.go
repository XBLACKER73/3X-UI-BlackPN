package service

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// ShopService stores the bot shop's settings and the orders customers place.
type ShopService struct{}

// ShopPlan is one priced package the bot offers. Category groups plans into a
// menu section; an empty category keeps the plan on the top-level list.
type ShopPlan struct {
	Id        string `json:"id"`
	Category  string `json:"category,omitempty"`
	TrafficGB int64  `json:"trafficGb"`
	Days      int    `json:"days"`
	Price     int64  `json:"price"`
}

// ShopConfig is the shop's settings with its plans decoded. The panel edits
// this exact shape, so its JSON names stay stable.
type ShopConfig struct {
	Enable     bool       `json:"enable"`
	CardNumber string     `json:"cardNumber"`
	CardHolder string     `json:"cardHolder"`
	InboundIds []int      `json:"inboundIds"`
	Plans      []ShopPlan `json:"plans"`
}

const shopConfigRowID = 1

// ErrShopOrderPending stops a buyer from stacking unpaid orders.
var ErrShopOrderPending = errors.New("a shop order is already pending for this user")

// ErrShopOrderNotPending refuses to act on an order an admin already handled.
var ErrShopOrderNotPending = errors.New("this shop order is not pending")

// ErrShopNoInbound refuses delivery when no inbound is configured to sell.
var ErrShopNoInbound = errors.New("no inbound is selected for the shop")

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
	cfg := &ShopConfig{InboundIds: []int{}, Plans: DefaultShopPlans()}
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
	cfg.InboundIds = []int{}
	if strings.TrimSpace(row.InboundIds) != "" {
		_ = json.Unmarshal([]byte(row.InboundIds), &cfg.InboundIds)
	}
	if len(cfg.InboundIds) == 0 && row.InboundId > 0 {
		cfg.InboundIds = []int{row.InboundId}
	}
	if cfg.InboundIds == nil {
		cfg.InboundIds = []int{}
	}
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
	inboundIds, err := json.Marshal(cfg.InboundIds)
	if err != nil {
		return err
	}
	firstInbound := 0
	if len(cfg.InboundIds) > 0 {
		firstInbound = cfg.InboundIds[0]
	}
	// FirstOrCreate + Assign is the upsert: Save alone would UPDATE zero rows
	// on a fresh panel and silently never store the settings.
	row := model.ShopConfig{Id: shopConfigRowID}
	return db.Where("id = ?", shopConfigRowID).
		Assign(model.ShopConfig{
			Enable:     cfg.Enable,
			CardNumber: cfg.CardNumber,
			CardHolder: cfg.CardHolder,
			InboundId:  firstInbound,
			InboundIds: string(inboundIds),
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
func (s *ShopService) CreateOrder(tgUserID int64, plan ShopPlan, inboundIds []int) (*model.ShopOrder, error) {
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
	firstInbound := 0
	if len(inboundIds) > 0 {
		firstInbound = inboundIds[0]
	}
	inboundIdsJSON, _ := json.Marshal(inboundIds)
	order := &model.ShopOrder{
		TgUserID:   tgUserID,
		PlanId:     plan.Id,
		PlanTitle:  fmt.Sprintf("%dGB/%dd", plan.TrafficGB, plan.Days),
		TrafficGB:  plan.TrafficGB,
		Days:       plan.Days,
		Price:      plan.Price,
		InboundId:  firstInbound,
		InboundIds: string(inboundIdsJSON),
		Status:     model.ShopOrderPending,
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

// AllOrders lists the newest orders for the panel's shop page.
func (s *ShopService) AllOrders(limit int) ([]model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	orders := make([]model.ShopOrder, 0)
	err := db.Order("id DESC").Limit(limit).Find(&orders).Error
	return orders, err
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

// ApproveOrder claims a pending order and creates its client, so the panel and
// the bot deliver through one path.
func (s *ShopService) ApproveOrder(id int) (*model.ShopOrder, error) {
	order, err := s.GetOrder(id)
	if err != nil {
		return nil, err
	}
	if order.Status != model.ShopOrderPending {
		return nil, ErrShopOrderNotPending
	}
	inboundIDs := []int{}
	if strings.TrimSpace(order.InboundIds) != "" {
		_ = json.Unmarshal([]byte(order.InboundIds), &inboundIDs)
	}
	if len(inboundIDs) == 0 && order.InboundId > 0 {
		inboundIDs = []int{order.InboundId}
	}
	if len(inboundIDs) == 0 {
		if cfg, cfgErr := s.GetConfig(); cfgErr == nil {
			inboundIDs = append([]int{}, cfg.InboundIds...)
		}
	}
	inboundService := InboundService{}
	validIDs := make([]int, 0, len(inboundIDs))
	for _, inboundID := range inboundIDs {
		inbound, err := inboundService.GetInbound(inboundID)
		if err == nil && inbound != nil {
			validIDs = append(validIDs, inbound.Id)
		}
	}
	if len(validIDs) == 0 {
		return nil, ErrShopNoInbound
	}
	email := s.newOrderEmail(order.TgUserID)
	claimed, err := s.ClaimOrder(id, email)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, ErrShopOrderNotPending
	}
	clientService := ClientService{}
	needRestart, err := clientService.Create(&inboundService, &ClientCreatePayload{
		Client: model.Client{
			Email:      email,
			Enable:     true,
			TotalGB:    order.TrafficGB * 1024 * 1024 * 1024,
			ExpiryTime: time.Now().AddDate(0, 0, order.Days).UnixMilli(),
			TgID:       order.TgUserID,
			SubID:      shopRandomToken(16),
			Comment:    "shop order #" + strconv.Itoa(order.Id),
		},
		InboundIds: validIDs,
	})
	if needRestart {
		xrayService := XrayService{}
		xrayService.SetToNeedRestart()
	}
	if err != nil {
		if reopenErr := s.ReopenOrder(id); reopenErr != nil {
			return nil, errors.Join(err, reopenErr)
		}
		return nil, err
	}
	order.Email = email
	order.Status = model.ShopOrderApproved
	return order, nil
}

// newOrderEmail builds an unbound client email for a buyer, retrying on a clash.
func (s *ShopService) newOrderEmail(tgUserID int64) string {
	prefix := "tg" + strconv.FormatInt(tgUserID, 10)
	inboundService := InboundService{}
	for range 3 {
		email := prefix + "-" + shopRandomToken(6)
		if _, _, err := inboundService.GetClientByEmail(email); err != nil {
			return email
		}
	}
	return prefix + "-" + shopRandomToken(10)
}

// shopRandomToken returns lowercase letters and digits, the shape a subId takes.
func shopRandomToken(length int) string {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil {
		return strings.Repeat("0", length)
	}
	out := make([]byte, length)
	for i, b := range raw {
		out[i] = charset[int(b)%len(charset)]
	}
	return string(out)
}

// ShopCategories returns the plan categories in first-seen order, without the
// empty one; plans with no category stay on the top-level list.
func ShopCategories(plans []ShopPlan) []string {
	seen := map[string]bool{}
	out := make([]string, 0)
	for _, plan := range plans {
		name := strings.TrimSpace(plan.Category)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

// PlansInCategory keeps the plans a category shows, plus every uncategorised
// plan when the category is empty.
func PlansInCategory(plans []ShopPlan, category string) []ShopPlan {
	out := make([]ShopPlan, 0, len(plans))
	for _, plan := range plans {
		if strings.TrimSpace(plan.Category) == category {
			out = append(out, plan)
		}
	}
	return out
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
