package service

import (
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

// Usage-based Pay As You Go settings live in the settings table, next to the
// panel's other switches, so the main bot can read and write them without the
// shop row growing another dozen columns.
const (
	SettingKeyPaygUsageEnabled      = "payg_enabled"
	SettingKeyPaygUsageRates        = "payg_rates"
	SettingKeyPaygUsageMaxServices  = "payg_max_services_per_user"
	SettingKeyPaygUsagePanelServer  = "payg_panel_server_id"
	SettingKeyPaygUsageCycleSeconds = "payg_cycle_seconds"
	SettingKeyPaygUsageLowBalance   = "payg_low_balance_threshold"

	// Defaults match the product brief.
	defaultPaygMaxServices  = 5
	defaultPaygCycleSeconds = 600
	paygBytesPerGB          = int64(1024 * 1024 * 1024)
	paygMillisPerDay        = int64(24 * 60 * 60 * 1000)
)

var (
	// ErrUsagePaygOff refuses a PayG action while the feature is off.
	ErrUsagePaygOff = errors.New("usage-based pay-as-you-go is switched off")
	// ErrUsagePaygWallet refuses provisioning while the wallet is off, because
	// there is no balance to bill usage from.
	ErrUsagePaygWallet = errors.New("the wallet must be enabled before usage-based pay-as-you-go can bill")
	// ErrUsagePaygLimit refuses a service past the per-user cap.
	ErrUsagePaygLimit = errors.New("this account already has the maximum number of pay-as-you-go services")
	// ErrUsagePaygNoRate refuses provisioning or billing when no rate matches.
	ErrUsagePaygNoRate = errors.New("no pay-as-you-go rate matches this service")
	// ErrUsagePaygSettings rejects malformed settings.
	ErrUsagePaygSettings = errors.New("invalid pay-as-you-go settings")
	// ErrUsagePaygSubNotFound names a service that no longer exists.
	ErrUsagePaygSubNotFound = errors.New("pay-as-you-go service not found")
)

// PaygTier is one volume slice of a per-GB rate. UpToGB is the cumulative
// boundary of the slice; 0 on the final tier means "the rest".
type PaygTier struct {
	UpToGB     int64 `json:"upToGb"`
	PricePerGB int64 `json:"pricePerGb"`
}

// PaygRatePrices what one billing cycle of a PayG service costs. A rate with
// PanelServerID, GroupName or InboundID set only applies to matching services;
// the rate with no filters (or key "default") is the fallback. More specific
// matches win over broader ones.
type PaygRate struct {
	Key               string     `json:"key"`
	Title             string     `json:"title,omitempty"`
	PanelServerID     string     `json:"panelServerId,omitempty"`
	GroupName         string     `json:"groupName,omitempty"`
	InboundID         int        `json:"inboundId,omitempty"`
	PricePerGB        int64      `json:"pricePerGb"`
	PricePerDay       int64      `json:"pricePerDay"`
	PricePerExtraUser int64      `json:"pricePerExtraUser"`
	Tiers             []PaygTier `json:"tiers,omitempty"`
}

// UsagePaygSettings is the full configuration of usage-based PayG.
type UsagePaygSettings struct {
	Enabled             bool       `json:"enabled"`
	Rates               []PaygRate `json:"rates"`
	MaxServicesPerUser  int        `json:"maxServicesPerUser"`
	PanelServerID       string     `json:"panelServerId"`
	CycleSeconds        int        `json:"cycleSeconds"`
	LowBalanceThreshold int64      `json:"lowBalanceThreshold"`
}

func readUsagePaygSetting(db *gorm.DB, key string) string {
	if db == nil {
		return ""
	}
	var row model.Setting
	if err := db.Where("key = ?", key).First(&row).Error; err != nil {
		return ""
	}
	return row.Value
}

// GetUsagePaygSettings reads the current configuration with defaults applied.
func GetUsagePaygSettings() (*UsagePaygSettings, error) {
	db := database.GetDB()
	settings := &UsagePaygSettings{
		MaxServicesPerUser: defaultPaygMaxServices,
		CycleSeconds:       defaultPaygCycleSeconds,
	}
	if db == nil {
		return settings, nil
	}
	settings.Enabled = parseUsageBool(readUsagePaygSetting(db, SettingKeyPaygUsageEnabled), false)
	if v, err := strconv.Atoi(strings.TrimSpace(readUsagePaygSetting(db, SettingKeyPaygUsageMaxServices))); err == nil && v > 0 {
		settings.MaxServicesPerUser = v
	}
	settings.PanelServerID = strings.TrimSpace(readUsagePaygSetting(db, SettingKeyPaygUsagePanelServer))
	if v, err := strconv.Atoi(strings.TrimSpace(readUsagePaygSetting(db, SettingKeyPaygUsageCycleSeconds))); err == nil && v > 0 {
		settings.CycleSeconds = v
	}
	if v, err := strconv.ParseInt(strings.TrimSpace(readUsagePaygSetting(db, SettingKeyPaygUsageLowBalance)), 10, 64); err == nil && v >= 0 {
		settings.LowBalanceThreshold = v
	}
	rawRates := strings.TrimSpace(readUsagePaygSetting(db, SettingKeyPaygUsageRates))
	if rawRates != "" {
		var rates []PaygRate
		if err := json.Unmarshal([]byte(rawRates), &rates); err == nil {
			settings.Rates = rates
		}
	}
	if settings.Rates == nil {
		settings.Rates = []PaygRate{}
	}
	return settings, nil
}

func parseUsageBool(raw string, fallback bool) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return fallback
	}
	return v
}

// SaveUsagePaygSettings validates and persists the configuration.
func SaveUsagePaygSettings(settings UsagePaygSettings) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	normalized, err := normalizeUsagePaygSettings(settings, true)
	if err != nil {
		return err
	}
	ratesJSON, err := json.Marshal(normalized.Rates)
	if err != nil {
		return err
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := saveSettingOn(tx, SettingKeyPaygUsageEnabled, strconv.FormatBool(normalized.Enabled)); err != nil {
			return err
		}
		if err := saveSettingOn(tx, SettingKeyPaygUsageRates, string(ratesJSON)); err != nil {
			return err
		}
		if err := saveSettingOn(tx, SettingKeyPaygUsageMaxServices, strconv.Itoa(normalized.MaxServicesPerUser)); err != nil {
			return err
		}
		if err := saveSettingOn(tx, SettingKeyPaygUsagePanelServer, normalized.PanelServerID); err != nil {
			return err
		}
		if err := saveSettingOn(tx, SettingKeyPaygUsageCycleSeconds, strconv.Itoa(normalized.CycleSeconds)); err != nil {
			return err
		}
		return saveSettingOn(tx, SettingKeyPaygUsageLowBalance, strconv.FormatInt(normalized.LowBalanceThreshold, 10))
	})
}

func normalizeUsagePaygSettings(settings UsagePaygSettings, strict bool) (*UsagePaygSettings, error) {
	out := settings
	out.PanelServerID = strings.TrimSpace(out.PanelServerID)
	if len(out.PanelServerID) > 128 {
		return nil, fmt.Errorf("%w: panel server id is too long", ErrUsagePaygSettings)
	}
	if out.MaxServicesPerUser == 0 {
		out.MaxServicesPerUser = defaultPaygMaxServices
	}
	if out.MaxServicesPerUser < 1 || out.MaxServicesPerUser > 1000 {
		return nil, fmt.Errorf("%w: max services per user must be between 1 and 1000", ErrUsagePaygSettings)
	}
	if out.CycleSeconds == 0 {
		out.CycleSeconds = defaultPaygCycleSeconds
	}
	if out.CycleSeconds < 1 || out.CycleSeconds > 86400 {
		return nil, fmt.Errorf("%w: cycle seconds must be between 1 and 86400", ErrUsagePaygSettings)
	}
	if out.LowBalanceThreshold < 0 || out.LowBalanceThreshold > shopMaxReward {
		return nil, fmt.Errorf("%w: low balance threshold is out of range", ErrUsagePaygSettings)
	}
	if len(out.Rates) > 100 {
		return nil, fmt.Errorf("%w: too many rates", ErrUsagePaygSettings)
	}
	seen := map[string]bool{}
	hasDefault := false
	out.Rates = make([]PaygRate, 0, len(out.Rates))
	for i, rate := range out.Rates {
		rate.Key = strings.TrimSpace(rate.Key)
		rate.Title = strings.TrimSpace(rate.Title)
		rate.PanelServerID = strings.TrimSpace(rate.PanelServerID)
		rate.GroupName = strings.TrimSpace(rate.GroupName)
		if len(rate.Title) > 80 || len(rate.PanelServerID) > 128 || len(rate.GroupName) > 128 {
			return nil, fmt.Errorf("%w: rate labels are too long", ErrUsagePaygSettings)
		}
		if rate.InboundID < 0 {
			return nil, fmt.Errorf("%w: inbound id can not be negative", ErrUsagePaygSettings)
		}
		if rate.PricePerGB < 0 || rate.PricePerGB > shopMaxReward ||
			rate.PricePerDay < 0 || rate.PricePerDay > shopMaxReward ||
			rate.PricePerExtraUser < 0 || rate.PricePerExtraUser > shopMaxReward {
			return nil, fmt.Errorf("%w: rate prices are out of range", ErrUsagePaygSettings)
		}
		isDefault := rate.PanelServerID == "" && rate.GroupName == "" && rate.InboundID == 0
		if rate.Key == "" {
			if isDefault {
				rate.Key = "default"
			} else {
				rate.Key = fmt.Sprintf("rate-%d", i+1)
			}
		}
		if rate.Key == "default" {
			isDefault = true
		}
		if seen[rate.Key] {
			return nil, fmt.Errorf("%w: duplicate rate key %q", ErrUsagePaygSettings, rate.Key)
		}
		seen[rate.Key] = true
		if isDefault {
			hasDefault = true
		}
		if len(rate.Tiers) > 20 {
			return nil, fmt.Errorf("%w: too many tiers in rate %q", ErrUsagePaygSettings, rate.Key)
		}
		if len(rate.Tiers) > 0 {
			var prev int64
			for j, tier := range rate.Tiers {
				if tier.PricePerGB < 0 || tier.PricePerGB > shopMaxReward {
					return nil, fmt.Errorf("%w: tier price is out of range", ErrUsagePaygSettings)
				}
				if tier.UpToGB < 0 {
					return nil, fmt.Errorf("%w: tier boundary can not be negative", ErrUsagePaygSettings)
				}
				last := j == len(rate.Tiers)-1
				if !last && tier.UpToGB <= prev {
					return nil, fmt.Errorf("%w: tier boundaries must rise and only the last tier may be open-ended", ErrUsagePaygSettings)
				}
				if last && tier.UpToGB != 0 && tier.UpToGB < prev {
					return nil, fmt.Errorf("%w: tier boundaries must rise", ErrUsagePaygSettings)
				}
				prev = tier.UpToGB
			}
		}
		out.Rates = append(out.Rates, rate)
	}
	if strict && out.Enabled && !hasDefault {
		return nil, fmt.Errorf("%w: a default rate without filters is required", ErrUsagePaygSettings)
	}
	return &out, nil
}

// rateMatchesService reports whether a rate applies to a service with the given
// panel/group/inbounds.
func rateMatchesService(rate PaygRate, panelServerID, groupName string, inboundIDs []int) bool {
	if rate.PanelServerID != "" && rate.PanelServerID != panelServerID {
		return false
	}
	if rate.GroupName != "" && !strings.EqualFold(rate.GroupName, groupName) {
		return false
	}
	if rate.InboundID > 0 {
		found := false
		for _, id := range inboundIDs {
			if id == rate.InboundID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// resolveUsagePaygRate picks the most specific matching rate. Ties prefer the
// default key, then the first rate the admin saved.
func resolveUsagePaygRate(settings *UsagePaygSettings, panelServerID, groupName string, inboundIDs []int) (PaygRate, bool) {
	if settings == nil || len(settings.Rates) == 0 {
		return PaygRate{}, false
	}
	best := PaygRate{}
	bestScore := -1
	bestDefault := false
	for _, rate := range settings.Rates {
		if !rateMatchesService(rate, panelServerID, groupName, inboundIDs) {
			continue
		}
		score := 0
		if rate.PanelServerID != "" {
			score += 1
		}
		if rate.GroupName != "" {
			score += 2
		}
		if rate.InboundID > 0 {
			score += 4
		}
		isDefault := rate.PanelServerID == "" && rate.GroupName == "" && rate.InboundID == 0
		if score > bestScore || (score == bestScore && isDefault && !bestDefault) {
			best = rate
			bestScore = score
			bestDefault = isDefault
		}
	}
	if bestScore < 0 {
		return PaygRate{}, false
	}
	return best, true
}

// findUsagePaygRateByKey returns the rate a subscription was provisioned with.
func findUsagePaygRateByKey(settings *UsagePaygSettings, key string) (PaygRate, bool) {
	if settings == nil {
		return PaygRate{}, false
	}
	for _, rate := range settings.Rates {
		if rate.Key == key {
			return rate, true
		}
	}
	return PaygRate{}, false
}

// PaygTrafficCharge turns a traffic delta into money using the rate's volume
// tiers, or the flat per-GB price when no tiers are configured.
func PaygTrafficCharge(trafficBytes int64, rate PaygRate) int64 {
	if trafficBytes <= 0 {
		return 0
	}
	if len(rate.Tiers) == 0 {
		return trafficBytes * rate.PricePerGB / paygBytesPerGB
	}
	remaining := trafficBytes
	var amount int64
	var prevBoundary int64
	for i, tier := range rate.Tiers {
		if remaining <= 0 {
			break
		}
		size := remaining
		if tier.UpToGB > 0 {
			capacity := (tier.UpToGB - prevBoundary) * paygBytesPerGB
			if capacity < 0 {
				capacity = 0
			}
			if capacity < size {
				size = capacity
			}
		}
		if size > 0 {
			amount += size * tier.PricePerGB / paygBytesPerGB
			remaining -= size
		}
		if tier.UpToGB > 0 {
			prevBoundary = tier.UpToGB
		}
		if i == len(rate.Tiers)-1 && remaining > 0 {
			// The last tier is the catch-all even when it carried a boundary.
			amount += remaining * tier.PricePerGB / paygBytesPerGB
			remaining = 0
		}
	}
	return amount
}

// UsagePaygCycleCharge computes one cycle's charge from its parts. The returned
// days value is a human-friendly day count for the invoice.
func UsagePaygCycleCharge(rate PaygRate, trafficBytes, elapsedMillis int64, extraUsers int) (amount int64, days int) {
	if elapsedMillis < 0 {
		elapsedMillis = 0
	}
	days = int(elapsedMillis / paygMillisPerDay)
	amount = PaygTrafficCharge(trafficBytes, rate)
	if rate.PricePerDay > 0 && elapsedMillis > 0 {
		amount += elapsedMillis * rate.PricePerDay / paygMillisPerDay
	}
	if rate.PricePerExtraUser > 0 && extraUsers > 0 && elapsedMillis > 0 {
		amount += int64(extraUsers) * elapsedMillis * rate.PricePerExtraUser / paygMillisPerDay
	}
	return amount, days
}

// UsagePaygActive reports whether usage-based PayG is switched on.
func UsagePaygActive() bool {
	settings, err := GetUsagePaygSettings()
	return err == nil && settings.Enabled && len(settings.Rates) > 0
}

// decodeUsagePaygInboundIDs reads a subscription's stored inbound ids.
func decodeUsagePaygInboundIDs(raw string) []int {
	ids := []int{}
	if strings.TrimSpace(raw) == "" {
		return ids
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []int{}
	}
	return ids
}

// ProvisionUsagePayg creates one wallet-billed service and records it so the
// billing cycle charges only services provisioned through this path.
func (s *ShopService) ProvisionUsagePayg(tgUserID int64) (*model.PaygSubscription, error) {
	if tgUserID <= 0 {
		return nil, errors.New("invalid telegram user id")
	}
	settings, err := GetUsagePaygSettings()
	if err != nil {
		return nil, err
	}
	if !settings.Enabled {
		return nil, ErrUsagePaygOff
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.WalletEnable {
		return nil, ErrUsagePaygWallet
	}
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}

	usagePaygMu.Lock()
	defer usagePaygMu.Unlock()

	var count int64
	if err := db.Model(&model.PaygSubscription{}).
		Where("tg_user_id = ?", tgUserID).Count(&count).Error; err != nil {
		return nil, err
	}
	if int(count) >= settings.MaxServicesPerUser {
		return nil, ErrUsagePaygLimit
	}

	inboundIDs, err := s.resolveShopInbounds(nil)
	if err != nil {
		return nil, err
	}
	group := ""
	rate, ok := resolveUsagePaygRate(settings, settings.PanelServerID, group, inboundIDs)
	if !ok {
		return nil, ErrUsagePaygNoRate
	}
	if rate.GroupName != "" {
		group = rate.GroupName
	}
	// A rate narrowed to one inbound sells that inbound, provided it exists.
	if rate.InboundID > 0 {
		inboundService := InboundService{}
		if inbound, iErr := inboundService.GetInbound(rate.InboundID); iErr == nil && inbound != nil {
			inboundIDs = []int{inbound.Id}
			rate, ok = resolveUsagePaygRate(settings, settings.PanelServerID, group, inboundIDs)
			if !ok {
				return nil, ErrUsagePaygNoRate
			}
		}
	}
	inboundJSON, err := json.Marshal(inboundIDs)
	if err != nil {
		return nil, err
	}

	email := fmt.Sprintf("payg%d-%s", tgUserID, shopRandomToken(6))
	inboundService := InboundService{}
	clientService := ClientService{}
	needRestart, err := clientService.Create(&inboundService, &ClientCreatePayload{
		Client: model.Client{
			Email:   email,
			Enable:  true,
			TgID:    tgUserID,
			SubID:   shopRandomToken(16),
			Group:   group,
			Comment: "payg usage",
		},
		InboundIds: inboundIDs,
	})
	if needRestart {
		xrayService := XrayService{}
		xrayService.SetToNeedRestart()
	}
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	sub := &model.PaygSubscription{
		TgUserID:      tgUserID,
		Email:         email,
		InboundIds:    string(inboundJSON),
		GroupName:     group,
		PanelServerID: settings.PanelServerID,
		RateKey:       rate.Key,
		Status:        model.PaygServiceActive,
		ProvisionedAt: now,
		LastBilledAt:  now,
	}
	if err := db.Create(sub).Error; err != nil {
		if _, _, delErr := clientService.BulkDelete(&inboundService, []string{email}, false); delErr != nil {
			logger.Warning("payg: cannot roll back client after subscription save failed:", delErr)
		}
		return nil, err
	}
	return sub, nil
}

// ListPaygSubscriptions returns services for one user, or all services when
// tgUserID is 0 (the admin view).
func (s *ShopService) ListPaygSubscriptions(tgUserID int64) ([]model.PaygSubscription, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	rows := make([]model.PaygSubscription, 0)
	q := db.Model(&model.PaygSubscription{})
	if tgUserID > 0 {
		q = q.Where("tg_user_id = ?", tgUserID)
	}
	if err := q.Order("id DESC").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetPaygSubscription loads one service by id.
func (s *ShopService) GetPaygSubscription(id int) (*model.PaygSubscription, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	sub := &model.PaygSubscription{}
	if err := db.First(sub, "id = ?", id).Error; err != nil {
		if database.IsNotFound(err) {
			return nil, ErrUsagePaygSubNotFound
		}
		return nil, err
	}
	return sub, nil
}

// PaygInvoices returns deduction history, optionally narrowed to one service or
// one customer (0 means every row).
func (s *ShopService) PaygInvoices(serviceID int, tgUserID int64, limit int) ([]model.PaygUsageInvoice, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows := make([]model.PaygUsageInvoice, 0, limit)
	q := db.Model(&model.PaygUsageInvoice{})
	if serviceID > 0 {
		q = q.Where("service_id = ?", serviceID)
	}
	if tgUserID > 0 {
		q = q.Where("tg_user_id = ?", tgUserID)
	}
	if err := q.Order("id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

func setUsagePaygClientEnable(email string, enable bool) error {
	if strings.TrimSpace(email) == "" {
		return nil
	}
	inboundService := InboundService{}
	clientService := ClientService{}
	changed, needRestart, err := clientService.SetClientEnableByEmail(&inboundService, email, enable)
	if needRestart || changed {
		xrayService := XrayService{}
		xrayService.SetToNeedRestart()
	}
	return err
}

// SuspendPaygSubscription stops billing and disconnects the service until an
// admin resumes it.
func (s *ShopService) SuspendPaygSubscription(id int) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	sub, err := s.GetPaygSubscription(id)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	res := db.Model(&model.PaygSubscription{}).
		Where("id = ? AND status <> ?", id, model.PaygServiceSuspended).
		Updates(map[string]any{
			"status":              model.PaygServiceSuspended,
			"suspended_at":        now,
			"low_balance_alerted": true,
			"updated_at":          now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		if err := setUsagePaygClientEnable(sub.Email, false); err != nil {
			logger.Warning("payg: cannot disable client on suspend:", err)
		}
	}
	return nil
}

// ResumePaygSubscription re-enables a suspended service. Billing restarts now,
// so the suspended interval is not charged.
func (s *ShopService) ResumePaygSubscription(id int) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	sub, err := s.GetPaygSubscription(id)
	if err != nil {
		return err
	}
	currentTraffic := int64(0)
	inboundService := InboundService{}
	if traffic, tErr := inboundService.GetClientTrafficByEmail(sub.Email); tErr == nil && traffic != nil {
		currentTraffic = traffic.Up + traffic.Down
	}
	now := time.Now().UnixMilli()
	res := db.Model(&model.PaygSubscription{}).
		Where("id = ? AND status = ?", id, model.PaygServiceSuspended).
		Updates(map[string]any{
			"status":              model.PaygServiceActive,
			"suspended_at":        0,
			"last_billed_at":      now,
			"last_traffic_bytes":  currentTraffic,
			"low_balance_alerted": false,
			"updated_at":          now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		if err := setUsagePaygClientEnable(sub.Email, true); err != nil {
			logger.Warning("payg: cannot enable client on resume:", err)
		}
	}
	return nil
}

var usagePaygMu sync.Mutex

// RunUsagePaygBilling charges every active PayG service whose cycle has come.
// It returns the number of invoices written.
func (s *ShopService) RunUsagePaygBilling(now time.Time) (int, error) {
	settings, err := GetUsagePaygSettings()
	if err != nil {
		return 0, err
	}
	if !settings.Enabled {
		return 0, nil
	}
	db := database.GetDB()
	if db == nil {
		return 0, errors.New("database is not ready")
	}
	usagePaygMu.Lock()
	defer usagePaygMu.Unlock()

	var subs []model.PaygSubscription
	if err := db.Where("status = ?", model.PaygServiceActive).
		Order("id ASC").Find(&subs).Error; err != nil {
		return 0, err
	}
	cycleMillis := int64(settings.CycleSeconds) * 1000
	if cycleMillis <= 0 {
		cycleMillis = int64(defaultPaygCycleSeconds) * 1000
	}
	nowMillis := now.UnixMilli()
	billed := 0
	for i := range subs {
		sub := &subs[i]
		last := sub.LastBilledAt
		if last == 0 {
			last = sub.ProvisionedAt
		}
		if last == 0 || nowMillis-last < cycleMillis {
			continue
		}
		invoiced, billErr := s.billUsagePaygSubscription(sub, settings, last, nowMillis)
		if billErr != nil {
			logger.Warning("payg: billing failed for service", sub.Id, ":", billErr)
			continue
		}
		if invoiced {
			billed++
		}
	}
	return billed, nil
}

// billUsagePaygSubscription prices one service's usage and settles it against
// the wallet inside one transaction, capping the charge at the balance and
// suspending the service when the balance cannot cover the bill.
func (s *ShopService) billUsagePaygSubscription(sub *model.PaygSubscription, settings *UsagePaygSettings, lastBilledAt, nowMillis int64) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	inboundIDs := decodeUsagePaygInboundIDs(sub.InboundIds)
	rate, ok := findUsagePaygRateByKey(settings, sub.RateKey)
	if !ok || !rateMatchesService(rate, sub.PanelServerID, sub.GroupName, inboundIDs) {
		rate, ok = resolveUsagePaygRate(settings, sub.PanelServerID, sub.GroupName, inboundIDs)
	}
	if !ok {
		return false, ErrUsagePaygNoRate
	}

	// Read the client's cumulative traffic. A reset makes the total drop, in
	// which case the new total is this period's usage.
	inboundService := InboundService{}
	totalBytes := int64(0)
	if traffic, err := inboundService.GetClientTrafficByEmail(sub.Email); err == nil && traffic != nil {
		totalBytes = traffic.Up + traffic.Down
	}
	trafficDelta := totalBytes - sub.LastTrafficBytes
	if trafficDelta < 0 {
		trafficDelta = totalBytes
	}
	var extraUsers int
	if count, err := countExtraUsagePaygUsers(db, sub.TgUserID); err == nil {
		extraUsers = count
	}

	elapsed := nowMillis - lastBilledAt
	amount, days := UsagePaygCycleCharge(rate, trafficDelta, elapsed, extraUsers)

	invoiced := false
	insufficient := false
	balanceAfter := int64(0)
	charged := int64(0)
	lowBalanceAlert := false
	alertThreshold := settings.LowBalanceThreshold

	err := db.Transaction(func(tx *gorm.DB) error {
		var wallet model.ShopWallet
		balance := int64(0)
		wErr := tx.Where("tg_user_id = ?", sub.TgUserID).First(&wallet).Error
		if wErr == nil {
			balance = wallet.Balance
		} else if !database.IsNotFound(wErr) {
			return wErr
		}
		charge := amount
		if charge < 0 {
			charge = 0
		}
		if charge > balance {
			charge = balance
			insufficient = amount > 0
		}
		charged = charge
		balanceAfter = balance - charge

		// Claim the cycle first: a second biller sees a changed last_billed_at
		// and does nothing.
		status := model.PaygServiceActive
		updates := map[string]any{
			"last_billed_at":     nowMillis,
			"last_traffic_bytes": totalBytes,
			"last_extra_users":   extraUsers,
			"updated_at":         nowMillis,
		}
		alert := sub.LowBalanceAlerted
		if insufficient {
			status = model.PaygServiceSuspended
			updates["status"] = status
			updates["suspended_at"] = nowMillis
			alert = true
			updates["low_balance_alerted"] = alert
		} else if alertThreshold > 0 {
			if balanceAfter <= alertThreshold {
				if !alert {
					lowBalanceAlert = true
					alert = true
					updates["low_balance_alerted"] = true
				}
			} else if alert {
				alert = false
				updates["low_balance_alerted"] = false
			}
		}
		res := tx.Model(&model.PaygSubscription{}).
			Where("id = ? AND last_billed_at = ? AND status = ?", sub.Id, lastBilledAt, model.PaygServiceActive).
			Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return nil
		}
		if amount <= 0 && !insufficient {
			sub.LastBilledAt = nowMillis
			sub.LastTrafficBytes = totalBytes
			sub.LastExtraUsers = extraUsers
			sub.LowBalanceAlerted = alert
			return nil
		}
		invoice := &model.PaygUsageInvoice{
			ServiceID:    sub.Id,
			TgUserID:     sub.TgUserID,
			Email:        sub.Email,
			PeriodStart:  lastBilledAt,
			PeriodEnd:    nowMillis,
			TrafficBytes: trafficDelta,
			ExtraUsers:   extraUsers,
			Days:         days,
			Amount:       amount,
			Charged:      charged,
			BalanceAfter: balanceAfter,
			Suspended:    insufficient,
		}
		if err := tx.Create(invoice).Error; err != nil {
			return err
		}
		if charge > 0 {
			if err := debitWalletTx(tx, sub.TgUserID, charge, model.ShopWalletPayg, invoice.Id); err != nil {
				return err
			}
		}
		invoiced = true
		sub.LastBilledAt = nowMillis
		sub.LastTrafficBytes = totalBytes
		sub.LastExtraUsers = extraUsers
		sub.LowBalanceAlerted = alert
		if insufficient {
			sub.Status = model.PaygServiceSuspended
			sub.SuspendedAt = nowMillis
		}
		return nil
	})
	if err != nil {
		return false, err
	}
	if insufficient {
		if err := setUsagePaygClientEnable(sub.Email, false); err != nil {
			logger.Warning("payg: cannot disable suspended client:", err)
		}
		NotifyBotUser(sub.TgUserID, fmt.Sprintf(
			"⚠️ سرویس PayG شما (#%d) به دلیل کمبود موجودی کیف پول به طور موقت تعلیق شد.\nصورتحساب این دوره: %d\nموجودی کیف پول: 0\nلطفاً کیف پول را شارژ کنید و برای فعال‌سازی مجدد با پشتیبانی در ارتباط باشید.",
			sub.Id, amount))
	} else if lowBalanceAlert {
		NotifyBotUser(sub.TgUserID, fmt.Sprintf(
			"🔔 هشدار کمبود موجودی برای سرویس PayG #%d:\nموجودی فعلی کیف پول: %d\nلطفاً برای جلوگیری از تعلیق سرویس، کیف پول را شارژ کنید.",
			sub.Id, balanceAfter))
	}
	return invoiced, nil
}

// countExtraUsagePaygUsers counts every client bound to the Telegram account
// beyond the first one; that count is what the per-extra-user rate bills.
func countExtraUsagePaygUsers(db *gorm.DB, tgUserID int64) (int, error) {
	var count int64
	if err := db.Model(&model.ClientRecord{}).Where("tg_id = ?", tgUserID).Count(&count).Error; err != nil {
		return 0, err
	}
	if count <= 1 {
		return 0, nil
	}
	return int(count) - 1, nil
}

// CurrentUsagePaygBytes returns the live traffic total that has accrued since
// the service's last invoice, for the customer's status screen.
func (s *ShopService) CurrentUsagePaygBytes(sub *model.PaygSubscription) (int64, error) {
	inboundService := InboundService{}
	traffic, err := inboundService.GetClientTrafficByEmail(sub.Email)
	if err != nil || traffic == nil {
		return 0, err
	}
	total := traffic.Up + traffic.Down
	delta := total - sub.LastTrafficBytes
	if delta < 0 {
		delta = total
	}
	return delta, nil
}
