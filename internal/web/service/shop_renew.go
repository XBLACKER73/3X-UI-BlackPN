package service

import (
	"encoding/json"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

// shopDayMillis is one day in the milliseconds a client expiry stores.
const shopDayMillis = int64(24 * 60 * 60 * 1000)

// ShopClientStatus is what a buyer reads on a delivered order: how much of the
// package is left and when it expires, without asking an admin.
type ShopClientStatus struct {
	Email            string `json:"email"`
	TotalGB          int64  `json:"totalGb"`
	UsedBytes        int64  `json:"usedBytes"`
	RemainingBytes   int64  `json:"remainingBytes"`
	UnlimitedTraffic bool   `json:"unlimitedTraffic"`
	ExpiryTime       int64  `json:"expiryTime"`
	Enable           bool   `json:"enable"`
}

// shopClientUsedBytes sums the traffic every inbound recorded for one client.
// A config sold in several inbounds has one row per inbound, so reading a single
// row would report less than the buyer actually spent.
func shopClientUsedBytes(email string) (int64, error) {
	db := database.GetDB()
	if db == nil {
		return 0, nil
	}
	var sums struct {
		Up   int64
		Down int64
	}
	err := db.Model(&xray.ClientTraffic{}).
		Where("email = ?", email).
		Select("COALESCE(SUM(up), 0) AS up, COALESCE(SUM(down), 0) AS down").
		Scan(&sums).Error
	if err != nil {
		return 0, err
	}
	return sums.Up + sums.Down, nil
}

// ClientStatus reads a delivered client's limits and live usage.
func (s *ShopService) ClientStatus(email string) (*ShopClientStatus, error) {
	if email == "" {
		return nil, ErrShopOrderNotFound
	}
	clientService := ClientService{}
	record, err := clientService.GetRecordByEmail(nil, email)
	if err != nil {
		if database.IsNotFound(err) {
			return nil, ErrShopOrderNotFound
		}
		return nil, err
	}
	used, err := shopClientUsedBytes(email)
	if err != nil {
		return nil, err
	}
	status := &ShopClientStatus{
		Email:            email,
		TotalGB:          record.TotalGB,
		UsedBytes:        used,
		ExpiryTime:       record.ExpiryTime,
		Enable:           record.Enable,
		UnlimitedTraffic: record.TotalGB <= 0,
	}
	if record.TotalGB > 0 {
		remaining := record.TotalGB - used
		if remaining < 0 {
			remaining = 0
		}
		status.RemainingBytes = remaining
	}
	return status, nil
}

// renewShopLimits computes the traffic cap and the expiry a renewal writes. An
// expiry in the past is extended from now, so a lapsed config comes back for a
// full term instead of ending immediately; an unlimited cap (0) stays unlimited.
func renewShopLimits(record *model.ClientRecord, used, planBytes int64, days int, mode string, now int64) (int64, int64) {
	expiry := record.ExpiryTime
	switch {
	case expiry < 0:
		// A negative expiry counts days from first use; a renewal extends that
		// window rather than replacing it with a date.
		expiry -= int64(days) * shopDayMillis
	case expiry == 0:
		expiry = 0
	default:
		base := expiry
		if base < now {
			base = now
		}
		expiry = base + int64(days)*shopDayMillis
	}

	total := record.TotalGB
	if total <= 0 {
		return 0, expiry
	}
	if mode == ShopRenewReset {
		return planBytes, expiry
	}
	remaining := total - used
	if remaining < 0 {
		remaining = 0
	}
	return remaining + planBytes, expiry
}

// RenewalPlan returns the plan a renewal of this order buys. The plan has to
// still be on sale, so a buyer never renews a package the shop withdrew; the
// trial is free and is never renewed for money.
func (s *ShopService) RenewalPlan(order *model.ShopOrder) (ShopPlan, error) {
	if order == nil || order.PlanId == ShopTrialPlanID || order.PlanId == ShopPaygPlanID {
		return ShopPlan{}, ErrShopPlanNotFound
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return ShopPlan{}, err
	}
	if !cfg.Enable {
		return ShopPlan{}, ErrShopClosed
	}
	if !cfg.RenewEnable {
		return ShopPlan{}, ErrShopRenewOff
	}
	plan, ok := s.FindPlan(cfg, order.PlanId)
	if !ok || !plan.Active() {
		return ShopPlan{}, ErrShopPlanNotFound
	}
	// A plan scheduled off the shelf is not sold again, renewal included, so the
	// window means what the owner set it to.
	if !plan.OnSale(time.Now().UnixMilli()) {
		return ShopPlan{}, ErrShopPlanOffSale
	}
	return plan, nil
}

// renewalTarget loads the order a buyer wants to renew and checks that it is
// theirs and already delivered. Another buyer's order reads as not found so the
// id in a button is not a way to learn what others bought.
func (s *ShopService) renewalTarget(tgUserID int64, orderID int) (*model.ShopOrder, error) {
	order, err := s.GetOrder(orderID)
	if err != nil {
		if database.IsNotFound(err) {
			return nil, ErrShopOrderNotFound
		}
		return nil, err
	}
	if order.TgUserID != tgUserID || order.Status != model.ShopOrderApproved || order.Email == "" {
		return nil, ErrShopOrderNotFound
	}
	return order, nil
}

// CreateRenewalOrder places a renewal order that waits for its receipt, exactly
// like a first purchase: the client is extended when an admin approves it.
func (s *ShopService) CreateRenewalOrder(tgUserID int64, orderID int) (*model.ShopOrder, error) {
	order, err := s.renewalTarget(tgUserID, orderID)
	if err != nil {
		return nil, err
	}
	plan, err := s.RenewalPlan(order)
	if err != nil {
		return nil, err
	}
	return s.createOrder(tgUserID, plan, orderInboundIDs(order), "", order.Email)
}

// PayRenewalFromWallet buys a renewal from the balance. It still lands in the
// admin queue, because the delivery extends a client the admin may want to see.
func (s *ShopService) PayRenewalFromWallet(tgUserID int64, orderID int) (*model.ShopOrder, error) {
	order, err := s.renewalTarget(tgUserID, orderID)
	if err != nil {
		return nil, err
	}
	plan, err := s.RenewalPlan(order)
	if err != nil {
		return nil, err
	}
	return s.payOrderFromWallet(tgUserID, plan, orderInboundIDs(order), "", order.Email)
}

// deliverShopClient delivers one order: a first sale creates the client, a
// renewal extends it. A renewal whose client is gone falls back to a fresh
// client, so a paid order is never lost.
func (s *ShopService) deliverShopClient(order *model.ShopOrder, inboundIDs []int, email string) (bool, error) {
	if order.RenewOf == "" {
		return s.createShopClient(order, inboundIDs, email)
	}
	needRestart, renewed, err := s.extendShopClient(order, email)
	if err != nil {
		return false, err
	}
	if renewed {
		return needRestart, nil
	}
	return s.createShopClient(order, inboundIDs, email)
}

// extendShopClient writes the renewed limits onto the client the order names.
// The record is checked against the buyer, so a stale order cannot be used to
// extend somebody else's config.
func (s *ShopService) extendShopClient(order *model.ShopOrder, email string) (bool, bool, error) {
	clientService := ClientService{}
	record, err := clientService.GetRecordByEmail(nil, email)
	if err != nil {
		if database.IsNotFound(err) {
			return false, false, nil
		}
		return false, false, err
	}
	if record.TgID != order.TgUserID {
		return false, false, nil
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return false, false, err
	}
	used, err := shopClientUsedBytes(email)
	if err != nil {
		return false, false, err
	}
	totalGB, expiry := renewShopLimits(record, used, order.TrafficGB*1024*1024*1024,
		order.Days, cfg.RenewMode, time.Now().UnixMilli())
	body, err := json.Marshal(map[string]any{
		"totalGB":    totalGB,
		"expiryTime": expiry,
		"enable":     true,
	})
	if err != nil {
		return false, false, err
	}
	inboundService := InboundService{}
	needRestart, err := clientService.UpdateByEmailJSON(&inboundService, email, body)
	if err != nil {
		return false, false, err
	}
	return needRestart, true, nil
}
