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

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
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

// ErrShopOrderHasClient prevents rejecting an order with a partially created client.
var ErrShopOrderHasClient = errors.New("this order has a partially created client; retry approval or remove the client before rejecting")

// ErrShopQuoteUnavailable rejects an old, used or foreign payment button.
var ErrShopQuoteUnavailable = errors.New("this payment button is unavailable")

var (
	ErrShopInvalidPlan   = errors.New("invalid shop plan")
	ErrShopDuplicatePlan = errors.New("duplicate shop plan id")
)

// ErrShopNoInbound refuses delivery when no inbound is configured to sell.
var ErrShopNoInbound = errors.New("no inbound is selected for the shop")

// ErrShopNodePending keeps the order available until its nodes have synced.
var ErrShopNodePending = errors.New("client delivery is waiting for node synchronization; retry approval after the node syncs")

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

// ValidateShopPlan applies the panel's limits to every source of shop plans.
func ValidateShopPlan(plan ShopPlan) error {
	if strings.TrimSpace(plan.Id) == "" || plan.Id != strings.TrimSpace(plan.Id) ||
		plan.TrafficGB < 1 || plan.TrafficGB > 10000 || plan.Days < 1 || plan.Days > 3650 ||
		plan.Price < 0 || plan.Price > 9007199254740991 {
		return ErrShopInvalidPlan
	}
	return nil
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
		if err := json.Unmarshal([]byte(row.Plans), &plans); err == nil {
			if plans == nil {
				plans = []ShopPlan{}
			}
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
	if cfg == nil {
		return errors.New("shop settings are required")
	}
	seen := make(map[string]bool, len(cfg.Plans))
	for _, plan := range cfg.Plans {
		if err := ValidateShopPlan(plan); err != nil {
			return err
		}
		if seen[plan.Id] {
			return ErrShopDuplicatePlan
		}
		seen[plan.Id] = true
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
		Assign(map[string]any{
			"enable":      cfg.Enable,
			"card_number": cfg.CardNumber,
			"card_holder": cfg.CardHolder,
			"inbound_id":  firstInbound,
			"inbound_ids": string(inboundIds),
			"plans":       string(plans),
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

// CreateQuote persists the exact terms before the buyer sees payment details.
func (s *ShopService) CreateQuote(tgUserID int64, cfg *ShopConfig, plan ShopPlan) (*model.ShopQuote, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if tgUserID <= 0 || cfg == nil || !cfg.Enable || strings.TrimSpace(cfg.CardNumber) == "" || len(cfg.InboundIds) == 0 {
		return nil, errors.New("shop payment details are incomplete")
	}
	if err := ValidateShopPlan(plan); err != nil {
		return nil, err
	}
	token, err := shopRandomToken(24)
	if err != nil {
		return nil, err
	}
	inbounds, err := json.Marshal(cfg.InboundIds)
	if err != nil {
		return nil, err
	}
	quote := &model.ShopQuote{
		Token: token, TgUserID: tgUserID, PlanId: plan.Id, TrafficGB: plan.TrafficGB,
		Days: plan.Days, Price: plan.Price, CardNumber: cfg.CardNumber,
		CardHolder: cfg.CardHolder, InboundIds: string(inbounds),
	}
	if err := db.Create(quote).Error; err != nil {
		return nil, err
	}
	return quote, nil
}

// CreateOrderFromQuote consumes a buyer's quote and creates one pending order atomically.
func (s *ShopService) CreateOrderFromQuote(tgUserID int64, token string) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()
	var order *model.ShopOrder
	err := db.Transaction(func(tx *gorm.DB) error {
		var quote model.ShopQuote
		if err := tx.Where("token = ? AND tg_user_id = ?", token, tgUserID).First(&quote).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrShopQuoteUnavailable
			}
			return err
		}
		if quote.Used {
			return ErrShopQuoteUnavailable
		}
		var pending int64
		if err := tx.Model(&model.ShopOrder{}).
			Where("tg_user_id = ? AND status IN ?", tgUserID, []string{model.ShopOrderPending, model.ShopOrderProcessing}).
			Count(&pending).Error; err != nil {
			return err
		}
		if pending > 0 {
			return ErrShopOrderPending
		}
		var inboundIDs []int
		if err := json.Unmarshal([]byte(quote.InboundIds), &inboundIDs); err != nil || len(inboundIDs) == 0 {
			return ErrShopNoInbound
		}
		claimed := tx.Model(&model.ShopQuote{}).Where("id = ? AND used = ?", quote.Id, false).Update("used", true)
		if claimed.Error != nil {
			return claimed.Error
		}
		if claimed.RowsAffected != 1 {
			return ErrShopQuoteUnavailable
		}
		order = &model.ShopOrder{
			TgUserID: tgUserID, PlanId: quote.PlanId,
			PlanTitle: fmt.Sprintf("%dGB/%dd", quote.TrafficGB, quote.Days),
			TrafficGB: quote.TrafficGB, Days: quote.Days, Price: quote.Price,
			CardNumber: quote.CardNumber, CardHolder: quote.CardHolder,
			InboundId: inboundIDs[0], InboundIds: quote.InboundIds, Status: model.ShopOrderPending,
		}
		return tx.Create(order).Error
	})
	if err != nil {
		return nil, err
	}
	return order, nil
}

// CreateOrder records one pending order for a buyer.
func (s *ShopService) CreateOrder(tgUserID int64, plan ShopPlan, inboundIds []int) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if err := ValidateShopPlan(plan); err != nil {
		return nil, err
	}
	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()
	var pending int64
	err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status IN ?", tgUserID, []string{model.ShopOrderPending, model.ShopOrderProcessing}).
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

// ClaimOrder reserves a stable client identity before delivery starts.
func (s *ShopService) ClaimOrder(id int, email string) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	order, err := s.GetOrder(id)
	if err != nil {
		return false, err
	}
	if order.Status != model.ShopOrderPending {
		return false, nil
	}
	subID, expiry := order.DeliverySubID, order.DeliveryExpiry
	if order.DeliveryEmail != "" {
		email = order.DeliveryEmail
	} else {
		subID, err = shopRandomToken(24)
		if err != nil {
			return false, err
		}
		expiry = time.Now().AddDate(0, 0, order.Days).UnixMilli()
	}
	if email == "" || subID == "" || expiry == 0 {
		return false, errors.New("invalid shop delivery reservation")
	}
	res := db.Model(&model.ShopOrder{}).
		Where("id = ? AND status = ?", id, model.ShopOrderPending).
		Where("delivery_email = ? AND delivery_sub_id = ? AND delivery_expiry = ?", order.DeliveryEmail, order.DeliverySubID, order.DeliveryExpiry).
		Updates(map[string]any{
			"status":          model.ShopOrderProcessing,
			"delivery_email":  email,
			"delivery_sub_id": subID,
			"delivery_expiry": expiry,
			"updated_at":      time.Now().UnixMilli(),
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
	nodeIDs := make(map[int]struct{})
	for _, inboundID := range inboundIDs {
		inbound, err := inboundService.GetInbound(inboundID)
		if err != nil {
			return nil, fmt.Errorf("shop inbound %d: %w", inboundID, err)
		}
		if inbound == nil {
			return nil, fmt.Errorf("shop inbound %d: %w", inboundID, ErrShopNoInbound)
		}
		if inbound.NodeID != nil {
			nodeIDs[*inbound.NodeID] = struct{}{}
		}
	}
	if len(inboundIDs) == 0 {
		return nil, ErrShopNoInbound
	}
	email := order.DeliveryEmail
	if email == "" {
		email, err = s.newOrderEmail(order.TgUserID)
		if err != nil {
			return nil, err
		}
	}
	claimed, err := s.ClaimOrder(id, email)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, ErrShopOrderNotPending
	}
	defer func() {
		if value := recover(); value != nil {
			if reopenErr := s.ReopenOrder(id); reopenErr != nil {
				logger.Errorf("shop order %d: could not reopen after panic: %v", id, reopenErr)
			}
			panic(value)
		}
	}()
	order, err = s.GetOrder(id)
	if err != nil {
		return nil, errors.Join(err, s.ReopenOrder(id))
	}
	clientService := (ClientService{}).TrackNodeApplies()
	needRestart, err := clientService.Create(&inboundService, &ClientCreatePayload{
		Client: model.Client{
			Email:      order.DeliveryEmail,
			Enable:     true,
			TotalGB:    order.TrafficGB * 1024 * 1024 * 1024,
			ExpiryTime: order.DeliveryExpiry,
			TgID:       order.TgUserID,
			SubID:      order.DeliverySubID,
			Comment:    "shop order #" + strconv.Itoa(order.Id),
		},
		InboundIds: inboundIDs,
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
	// A retry can be a local no-op after the first attempt committed the client.
	// An unacknowledged node is only safe once its durable reconciliation clears.
	applied := make(map[int]bool)
	if response := clientService.NodeApplyResponse(); response != nil {
		for _, outcome := range response.NodeResults {
			if outcome.Status != "applied" {
				return nil, errors.Join(ErrShopNodePending, s.ReopenOrder(id))
			}
			applied[outcome.NodeID] = true
		}
	}
	for nodeID := range nodeIDs {
		if applied[nodeID] {
			continue
		}
		_, _, dirty, _, syncErr := (&NodeService{}).NodeSyncState(nodeID)
		if syncErr != nil {
			return nil, errors.Join(syncErr, s.ReopenOrder(id))
		}
		if dirty {
			return nil, errors.Join(ErrShopNodePending, s.ReopenOrder(id))
		}
	}
	result := database.GetDB().Model(&model.ShopOrder{}).
		Where("id = ? AND status = ? AND delivery_email = ?", id, model.ShopOrderProcessing, order.DeliveryEmail).
		Updates(map[string]any{"status": model.ShopOrderApproved, "email": order.DeliveryEmail, "updated_at": time.Now().UnixMilli()})
	if result.Error != nil {
		return nil, errors.Join(result.Error, s.ReopenOrder(id))
	}
	if result.RowsAffected != 1 {
		return nil, ErrShopOrderNotPending
	}
	order.Email = order.DeliveryEmail
	order.Status = model.ShopOrderApproved
	return order, nil
}

// newOrderEmail builds an unbound client email for a buyer, retrying on a clash.
func (s *ShopService) newOrderEmail(tgUserID int64) (string, error) {
	prefix := "tg" + strconv.FormatInt(tgUserID, 10)
	for range 3 {
		token, err := shopRandomToken(12)
		if err != nil {
			return "", err
		}
		email := prefix + "-" + token
		var count int64
		if err := database.GetDB().Model(&model.ClientRecord{}).Where("LOWER(email) = LOWER(?)", email).Count(&count).Error; err != nil {
			return "", err
		}
		if count == 0 {
			return email, nil
		}
	}
	return "", errors.New("could not reserve a unique shop client email")
}

// shopRandomToken returns lowercase letters and digits, the shape a subId takes.
func shopRandomToken(length int) (string, error) {
	const charset = "abcdefghijklmnopqrstuvwxyz0123456789"
	raw := make([]byte, length)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate shop token: %w", err)
	}
	out := make([]byte, length)
	for i, b := range raw {
		out[i] = charset[int(b)%len(charset)]
	}
	return string(out), nil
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
		Where("id = ? AND status = ?", id, model.ShopOrderProcessing).
		Updates(map[string]any{
			"status":     model.ShopOrderPending,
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
		Where("delivery_email = '' OR NOT EXISTS (SELECT 1 FROM clients WHERE LOWER(clients.email) = LOWER(shop_orders.delivery_email))").
		Updates(map[string]any{
			"status":     model.ShopOrderRejected,
			"updated_at": time.Now().UnixMilli(),
		})
	if res.Error != nil || res.RowsAffected == 1 {
		return res.RowsAffected == 1, res.Error
	}
	order, err := s.GetOrder(id)
	if err != nil {
		return false, err
	}
	if order.Status == model.ShopOrderPending && order.DeliveryEmail != "" {
		var count int64
		if err := db.Model(&model.ClientRecord{}).Where("LOWER(email) = LOWER(?)", order.DeliveryEmail).Count(&count).Error; err != nil {
			return false, err
		}
		if count > 0 {
			return false, ErrShopOrderHasClient
		}
	}
	return false, nil
}
