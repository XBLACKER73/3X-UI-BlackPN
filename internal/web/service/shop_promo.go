package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// Coupons, stock and the buyer blocklist are the shop's own promotion surface.
// A coupon narrows the price, stock caps how many copies may leave the store and
// the blocklist keeps one Telegram account out; all three are decided by the
// same service the panel edits and the bot sells through.

var (
	// ErrShopDiscountNotFound covers an unknown or malformed code, so a buyer
	// cannot tell the two apart by trying.
	ErrShopDiscountNotFound = errors.New("the discount code is not valid")
	// ErrShopDiscountOff says an admin switched the coupon off.
	ErrShopDiscountOff = errors.New("the discount code is disabled")
	// ErrShopDiscountExpired says the coupon is past its deadline.
	ErrShopDiscountExpired = errors.New("the discount code has expired")
	// ErrShopDiscountExhausted says the coupon ran out of uses.
	ErrShopDiscountExhausted = errors.New("the discount code has no uses left")
	// ErrShopDiscountPerUser says this buyer already used it as often as allowed.
	ErrShopDiscountPerUser = errors.New("this buyer already used the discount code")
	// ErrShopDiscountScope says the coupon does not cover this plan.
	ErrShopDiscountScope = errors.New("the discount code does not cover this plan")
	// ErrShopDiscountFirstOrder says the coupon is for a buyer's first purchase.
	ErrShopDiscountFirstOrder = errors.New("this discount code is for a first purchase")
	// ErrShopDiscountMinPrice says the plan is cheaper than the coupon allows.
	ErrShopDiscountMinPrice = errors.New("the plan is below the discount code's minimum price")
	// ErrShopDiscountExists refuses a second coupon with the same code.
	ErrShopDiscountExists = errors.New("a discount code with this code already exists")
	// ErrShopDiscountValue rejects a percentage or amount a buyer could not use.
	ErrShopDiscountValue = errors.New("the discount value is out of range")
	// ErrShopDiscountKind rejects a kind the shop cannot apply.
	ErrShopDiscountKind = errors.New("the discount kind is not percent or amount")
	// ErrShopOutOfStock refuses an order for a plan whose copies are gone.
	ErrShopOutOfStock = errors.New("this plan is sold out")
	// ErrShopBuyerBlocked refuses a buyer an admin has blocked.
	ErrShopBuyerBlocked = errors.New("this buyer is blocked by the shop")
)

// ShopDiscountQuote is the price after a coupon: what the plan cost, what came
// off and what the buyer pays.
type ShopDiscountQuote struct {
	Code     string `json:"code"`
	Original int64  `json:"original"`
	Amount   int64  `json:"amount"`
	Final    int64  `json:"final"`
	// Auto is the loyalty and sale part of Amount, which applies with or without
	// a code. Sale is the storewide-sale share of Auto, and SalePercent is the
	// rate that produced it, so the bot can name the offer it is showing.
	Auto        int64 `json:"auto"`
	Sale        int64 `json:"sale"`
	SalePercent int   `json:"salePercent"`
}

// ShopPlanCounts holds the approved and the open order counts per plan id in one
// read, so a plan list can show its remaining stock without a query per row.
type ShopPlanCounts struct {
	Sold map[string]int
	Open map[string]int
}

// SoldOf and OpenOf read one plan's counts, treating a missing plan as zero.
func (c *ShopPlanCounts) SoldOf(planID string) int {
	if c == nil || c.Sold == nil {
		return 0
	}
	return c.Sold[planID]
}

func (c *ShopPlanCounts) OpenOf(planID string) int {
	if c == nil || c.Open == nil {
		return 0
	}
	return c.Open[planID]
}

// RemainingOf is the copies left of a plan under these counts.
func (c *ShopPlanCounts) RemainingOf(plan ShopPlan) int {
	return plan.Remaining(c.SoldOf(plan.Id), c.OpenOf(plan.Id))
}

// ShopPlanCounts returns the approved and open order counts per plan in one
// connection each.
func (s *ShopService) PlanCounts() (*ShopPlanCounts, error) {
	db := database.GetDB()
	if db == nil {
		return &ShopPlanCounts{Sold: map[string]int{}, Open: map[string]int{}}, nil
	}
	counts := &ShopPlanCounts{Sold: map[string]int{}, Open: map[string]int{}}
	rows := []struct {
		PlanId string
		Total  int
	}{}
	if err := db.Model(&model.ShopOrder{}).
		Select("plan_id, COUNT(*) AS total").
		Where("status = ?", model.ShopOrderApproved).
		Group("plan_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts.Sold[row.PlanId] = row.Total
	}
	rows = rows[:0]
	if err := db.Model(&model.ShopOrder{}).
		Select("plan_id, COUNT(*) AS total").
		Where("status IN ?", []string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Group("plan_id").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, row := range rows {
		counts.Open[row.PlanId] = row.Total
	}
	return counts, nil
}

// StockRemaining is one plan's copies left, or -1 when it is unlimited.
func (s *ShopService) StockRemaining(planID string) (int, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return 0, err
	}
	plan, ok := s.FindPlan(cfg, planID)
	if !ok {
		return 0, ErrShopPlanNotFound
	}
	if !plan.Limited() {
		return -1, nil
	}
	counts, err := s.PlanCounts()
	if err != nil {
		return 0, err
	}
	return counts.RemainingOf(plan), nil
}

// normalizeDiscountCode accepts one code as buyers type it: letters and digits,
// case folded, so "off20" and " OFF-20 " both find the same coupon.
func normalizeDiscountCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	var out strings.Builder
	for _, r := range code {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			out.WriteRune(r)
		}
	}
	return out.String()
}

// decodeShopDiscount resolves a normalized code to its stored row.
func (s *ShopService) findDiscount(db *gorm.DB, code string) (*model.ShopDiscount, error) {
	if db == nil {
		db = database.GetDB()
	}
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if code == "" {
		return nil, ErrShopDiscountNotFound
	}
	row := model.ShopDiscount{}
	if err := db.First(&row, "code = ?", code).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrShopDiscountNotFound
		}
		return nil, err
	}
	return &row, nil
}

// QuoteDiscount prices a plan under a coupon without moving anything; an empty
// code answers the loyal-buyer price alone. The caller counts the redemption when
// it saves the order, which is where the use limit is enforced in one statement.
func (s *ShopService) QuoteDiscount(tgUserID int64, plan ShopPlan, code string) (*ShopDiscountQuote, error) {
	normalized := normalizeDiscountCode(code)
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	// The sale comes off the plan price first; the loyalty share and the coupon
	// then work from what is left, so a sale cannot make the coupon deeper than
	// the buyer's actual total.
	salePercent := SalePercentAt(&cfg.ShopSettings, time.Now())
	sale := plan.Price * int64(salePercent) / 100
	salePrice := plan.Price - sale
	loyalty, err := s.loyaltyDiscount(tgUserID, salePrice)
	if err != nil {
		return nil, err
	}
	base := salePrice - loyalty
	plain := &ShopDiscountQuote{
		Original: plan.Price, Amount: sale + loyalty, Final: base, Auto: sale + loyalty,
		Sale: sale, SalePercent: salePercent,
	}
	if normalized == "" {
		return plain, nil
	}
	discount, err := s.findDiscount(nil, normalized)
	if err != nil {
		return nil, err
	}
	if !discount.Enable {
		return nil, ErrShopDiscountOff
	}
	now := time.Now().UnixMilli()
	if discount.ExpiresAt > 0 && now > discount.ExpiresAt {
		return nil, ErrShopDiscountExpired
	}
	if discount.MaxUses > 0 && discount.Used >= discount.MaxUses {
		return nil, ErrShopDiscountExhausted
	}
	if plan.Price < discount.MinPrice {
		return nil, ErrShopDiscountMinPrice
	}
	if !discountCovers(*discount, plan) {
		return nil, ErrShopDiscountScope
	}
	db := database.GetDB()
	// A welcome offer belongs to a buyer with no purchase history: an open order
	// counts, so one buyer cannot take it twice by placing two checkouts at once.
	if discount.FirstOrder {
		var bought int64
		if err := db.Model(&model.ShopOrder{}).
			Where("tg_user_id = ? AND status IN ?", tgUserID,
				[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending, model.ShopOrderApproved}).
			Count(&bought).Error; err != nil {
			return nil, err
		}
		if bought > 0 {
			return nil, ErrShopDiscountFirstOrder
		}
	}
	perUser := discount.PerUserMax
	if perUser <= 0 {
		perUser = 1
	}
	var used int64
	if err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND discount_code = ? AND status IN ?", tgUserID, discount.Code,
			[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending, model.ShopOrderApproved}).
		Count(&used).Error; err != nil {
		return nil, err
	}
	if int(used) >= perUser {
		return nil, ErrShopDiscountPerUser
	}
	// The coupon takes its share of what the buyer would pay after the automatic
	// discounts, so the three stack without ever going below zero.
	amount := discountAmount(*discount, base)
	return &ShopDiscountQuote{
		Code:        discount.Code,
		Original:    plan.Price,
		Amount:      sale + loyalty + amount,
		Final:       base - amount,
		Auto:        sale + loyalty,
		Sale:        sale,
		SalePercent: salePercent,
	}, nil
}

// SalePercentAt reports the storewide sale in force at now, or 0 when it is off
// or outside its window. It is pure so the panel, the bot and the quote all read
// the same rule, including the open-ended boundaries.
func SalePercentAt(cfg *ShopSettings, now time.Time) int {
	if cfg == nil || !cfg.SaleEnable || cfg.SalePercent <= 0 {
		return 0
	}
	moment := now.UnixMilli()
	if cfg.SaleStartsAt > 0 && moment < cfg.SaleStartsAt {
		return 0
	}
	if cfg.SaleEndsAt > 0 && moment >= cfg.SaleEndsAt {
		return 0
	}
	return cfg.SalePercent
}

// loyaltyDiscount is the automatic share a repeat buyer gets off a plan price.
// It counts the buyer's approved orders, so the discount starts on the purchase
// after the threshold and a cancelled or rejected order never counts.
func (s *ShopService) loyaltyDiscount(tgUserID, price int64) (int64, error) {
	if tgUserID <= 0 || price <= 0 {
		return 0, nil
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return 0, err
	}
	if !cfg.LoyaltyEnable || cfg.LoyaltyPercent <= 0 || cfg.LoyaltyOrders <= 0 {
		return 0, nil
	}
	db := database.GetDB()
	if db == nil {
		return 0, nil
	}
	var count int64
	if err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status = ?", tgUserID, model.ShopOrderApproved).
		Count(&count).Error; err != nil {
		return 0, err
	}
	if int(count) < cfg.LoyaltyOrders {
		return 0, nil
	}
	amount := price * int64(cfg.LoyaltyPercent) / 100
	if amount > price {
		amount = price
	}
	return amount, nil
}

// discountAmount is the money a coupon takes off a price, never more than it.
func discountAmount(discount model.ShopDiscount, price int64) int64 {
	if price <= 0 {
		return 0
	}
	var amount int64
	if discount.Kind == model.ShopDiscountAmount {
		amount = discount.Value
	} else {
		amount = price * discount.Value / 100
	}
	if amount < 0 {
		return 0
	}
	if amount > price {
		return price
	}
	return amount
}

// discountCovers reports whether the coupon's plan and category lists include
// this plan. An empty list means the coupon covers the whole store.
func discountCovers(discount model.ShopDiscount, plan ShopPlan) bool {
	plans := decodeShopStringList(discount.Plans)
	if len(plans) > 0 && !slicesContains(plans, plan.Id) {
		return false
	}
	categories := decodeShopStringList(discount.Categories)
	if len(categories) > 0 {
		category := strings.TrimSpace(plan.Category)
		if !slicesContains(categories, category) {
			return false
		}
	}
	return true
}

func slicesContains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// claimDiscountTx spends one use of a coupon, refusing when another checkout
// took the last one in the meantime.
func claimDiscountTx(tx *gorm.DB, code string) error {
	if code == "" {
		return nil
	}
	res := tx.Model(&model.ShopDiscount{}).
		Where("code = ? AND (max_uses = 0 OR used < max_uses)", code).
		UpdateColumn("used", gorm.Expr("used + 1"))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrShopDiscountExhausted
	}
	return nil
}

// releaseDiscountTx returns the use an abandoned order held, so a cancelled
// checkout never costs the buyer a redemption.
func releaseDiscountTx(tx *gorm.DB, code string) error {
	if code == "" {
		return nil
	}
	return tx.Model(&model.ShopDiscount{}).
		Where("code = ? AND used > 0", code).
		UpdateColumn("used", gorm.Expr("used - 1")).Error
}

// SaveDiscount creates or replaces a coupon. An id of 0 creates one; the caller
// edits by id so a panel form cannot move a code between rows.
func (s *ShopService) SaveDiscount(discount model.ShopDiscount) (*model.ShopDiscount, error) {
	discount.Code = normalizeDiscountCode(discount.Code)
	if len(discount.Code) < 3 || len(discount.Code) > 32 {
		return nil, ErrShopDiscountNotFound
	}
	discount.Kind = strings.TrimSpace(strings.ToLower(discount.Kind))
	if discount.Kind == "" {
		discount.Kind = model.ShopDiscountPercent
	}
	if discount.Kind != model.ShopDiscountPercent && discount.Kind != model.ShopDiscountAmount {
		return nil, ErrShopDiscountKind
	}
	if discount.Kind == model.ShopDiscountPercent && (discount.Value <= 0 || discount.Value > 100) {
		return nil, ErrShopDiscountValue
	}
	if discount.Kind == model.ShopDiscountAmount && discount.Value <= 0 {
		return nil, ErrShopDiscountValue
	}
	if discount.MaxUses < 0 || discount.PerUserMax < 0 || discount.MinPrice < 0 || discount.ExpiresAt < 0 {
		return nil, ErrShopDiscountValue
	}
	plans := decodeShopStringList(discount.Plans)
	categories := decodeShopStringList(discount.Categories)
	discount.Plans = encodeShopStringList(plans)
	discount.Categories = encodeShopStringList(categories)
	discount.UpdatedAt = time.Now().UnixMilli()

	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if discount.Id <= 0 {
		discount.Used = 0
		discount.CreatedAt = discount.UpdatedAt
		if err := db.Create(&discount).Error; err != nil {
			if isUniqueViolation(err) {
				return nil, ErrShopDiscountExists
			}
			return nil, err
		}
		return &discount, nil
	}
	// Used is a counter, not a form field, and the row keeps its creation time.
	saved := model.ShopDiscount{}
	if err := db.First(&saved, "id = ?", discount.Id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrShopDiscountNotFound
		}
		return nil, err
	}
	discount.Code = saved.Code
	discount.Used = saved.Used
	discount.CreatedAt = saved.CreatedAt
	if err := db.Model(&model.ShopDiscount{}).Where("id = ?", discount.Id).
		Updates(map[string]any{
			"kind":         discount.Kind,
			"value":        discount.Value,
			"max_uses":     discount.MaxUses,
			"per_user_max": discount.PerUserMax,
			"min_price":    discount.MinPrice,
			"first_order":  discount.FirstOrder,
			"expires_at":   discount.ExpiresAt,
			"plans":        discount.Plans,
			"categories":   discount.Categories,
			"enable":       discount.Enable,
			"updated_at":   discount.UpdatedAt,
		}).Error; err != nil {
		return nil, err
	}
	return &discount, nil
}

// DeleteDiscount removes a coupon; the orders that used it keep their snapshot.
func (s *ShopService) DeleteDiscount(id int) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	res := db.Delete(&model.ShopDiscount{}, "id = ?", id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrShopDiscountNotFound
	}
	return nil
}

// ToggleDiscount flips the switch without touching the code or its counters.
func (s *ShopService) ToggleDiscount(id int, enable bool) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	res := db.Model(&model.ShopDiscount{}).Where("id = ?", id).
		Updates(map[string]any{"enable": enable, "updated_at": time.Now().UnixMilli()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrShopDiscountNotFound
	}
	return nil
}

// Discounts lists every coupon, newest first.
func (s *ShopService) Discounts() ([]model.ShopDiscount, error) {
	db := database.GetDB()
	if db == nil {
		return []model.ShopDiscount{}, nil
	}
	rows := make([]model.ShopDiscount, 0)
	err := db.Order("id DESC").Find(&rows).Error
	return rows, err
}

// GetDiscount reads one coupon by id, so an edit starts from the stored row.
func (s *ShopService) GetDiscount(id int) (*model.ShopDiscount, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	row := model.ShopDiscount{}
	if err := db.First(&row, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrShopDiscountNotFound
		}
		return nil, err
	}
	return &row, nil
}

// ShopStockAlert names a plan that just reached the low-stock threshold, so the
// admins hear about it before it sells out.
type ShopStockAlert struct {
	PlanID    string
	Title     string
	Remaining int
	Threshold int
}

// CheckStockAlert reports whether a limited plan is now at or below the alert
// threshold. It reads the live counts, so an approval and an admin approval in
// the panel both see the same remaining number.
func (s *ShopService) CheckStockAlert(planID string) (*ShopStockAlert, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if cfg.LowStockThreshold <= 0 {
		return nil, nil
	}
	plan, ok := s.FindPlan(cfg, planID)
	if !ok || !plan.Limited() {
		return nil, nil
	}
	counts, err := s.PlanCounts()
	if err != nil {
		return nil, err
	}
	remaining := counts.RemainingOf(plan)
	if remaining > cfg.LowStockThreshold {
		return nil, nil
	}
	return &ShopStockAlert{
		PlanID:    plan.Id,
		Title:     plan.Title(),
		Remaining: remaining,
		Threshold: cfg.LowStockThreshold,
	}, nil
}

// --- blocklist ---------------------------------------------------------------

// BlockedBuyers is the stored list, refreshed from the settings row.
func (s *ShopService) BlockedBuyers() ([]int64, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	return cfg.BlockedBuyers, nil
}

// IsBuyerBlocked reports whether the shop refuses this Telegram account.
func (s *ShopService) IsBuyerBlocked(tgUserID int64) (bool, error) {
	if tgUserID <= 0 {
		return false, nil
	}
	blocked, err := s.BlockedBuyers()
	if err != nil {
		return false, err
	}
	for _, id := range blocked {
		if id == tgUserID {
			return true, nil
		}
	}
	return false, nil
}

// BlockBuyer adds one id to the blocklist; blocking twice is harmless.
func (s *ShopService) BlockBuyer(tgUserID int64) error {
	if tgUserID <= 0 {
		return errors.New("a Telegram id must be positive")
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return err
	}
	settings := cfg.ShopSettings
	settings.BlockedBuyers = append(settings.BlockedBuyers, tgUserID)
	return s.SaveSettings(settings)
}

// UnblockBuyer removes one id from the blocklist.
func (s *ShopService) UnblockBuyer(tgUserID int64) error {
	cfg, err := s.GetConfig()
	if err != nil {
		return err
	}
	settings := cfg.ShopSettings
	next := make([]int64, 0, len(settings.BlockedBuyers))
	for _, id := range settings.BlockedBuyers {
		if id != tgUserID {
			next = append(next, id)
		}
	}
	settings.BlockedBuyers = next
	return s.SaveSettings(settings)
}

// --- helpers -----------------------------------------------------------------

// decodeShopStringList reads a JSON string list that may be empty or legacy.
func decodeShopStringList(raw string) []string {
	items := []string{}
	if strings.TrimSpace(raw) == "" {
		return items
	}
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return []string{}
	}
	return normalizeShopStringList(items)
}

// encodeShopStringList writes a list as JSON, never as null.
func encodeShopStringList(items []string) string {
	encoded, err := json.Marshal(items)
	if err != nil {
		return "[]"
	}
	return string(encoded)
}

// normalizeShopStringList trims, dedupes and sorts a scope list, dropping empties.
func normalizeShopStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	sort.Strings(out)
	return out
}

// normalizeBlockedBuyers drops duplicates and non-positive ids.
func normalizeBlockedBuyers(ids []int64) []int64 {
	out := make([]int64, 0, len(ids))
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// decodeShopBlockedBuyers reads the stored JSON list of refused Telegram ids.
func decodeShopBlockedBuyers(raw string) []int64 {
	ids := []int64{}
	if strings.TrimSpace(raw) == "" {
		return ids
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return []int64{}
	}
	return normalizeBlockedBuyers(ids)
}

// normalizeShopNoteList trims the canned notes and drops the repeats and blanks,
// keeping the order the owner typed so the bot's buttons read the way they were
// written. Rejection and delivery notes share it, so both stay readable lists.
func normalizeShopNoteList(notes []string) []string {
	out := make([]string, 0, len(notes))
	seen := map[string]bool{}
	for _, note := range notes {
		note = strings.TrimSpace(note)
		if note == "" {
			continue
		}
		key := strings.ToLower(note)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, note)
	}
	return out
}

// normalizeShopRejectReasons keeps the canned rejection notes in owner order.
func normalizeShopRejectReasons(reasons []string) []string {
	return normalizeShopNoteList(reasons)
}

// normalizeShopDeliverNotes keeps the canned delivery notes in owner order.
func normalizeShopDeliverNotes(notes []string) []string {
	return normalizeShopNoteList(notes)
}

// decodeShopRejectReasons reads the stored JSON list of canned notes.
func decodeShopRejectReasons(raw string) []string {
	return decodeShopNoteList(raw)
}

// decodeShopDeliverNotes reads the stored JSON list of delivery notes.
func decodeShopDeliverNotes(raw string) []string {
	return decodeShopNoteList(raw)
}

// decodeShopNoteList reads one stored JSON note array, answering an empty list
// for a blank or broken column so a bad row never hides the whole shop.
func decodeShopNoteList(raw string) []string {
	notes := []string{}
	if strings.TrimSpace(raw) == "" {
		return notes
	}
	if err := json.Unmarshal([]byte(raw), &notes); err != nil {
		return []string{}
	}
	return normalizeShopNoteList(notes)
}

// isUniqueViolation reports a duplicate-key error from either driver, so the
// caller can answer with a domain error instead of a driver string.
func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "unique") || strings.Contains(message, "duplicate")
}

// DiscountLabel is a short human description of a coupon, used by both surfaces.
func DiscountLabel(discount model.ShopDiscount) string {
	if discount.Kind == model.ShopDiscountAmount {
		return fmt.Sprintf("%s %d", discount.Code, discount.Value)
	}
	return fmt.Sprintf("%s %d%%", discount.Code, discount.Value)
}
