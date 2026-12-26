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
	"github.com/mhsanaei/3x-ui/v3/internal/logger"

	"gorm.io/gorm"
)

// ShopService stores the bot shop's settings, its priced plans and the orders
// customers place. The panel, the bot and the delivery path all read and write
// through this one service, so the shop has a single definition everywhere.
type ShopService struct{}

// ShopPlan is one priced package the bot offers. Category groups plans into a
// menu section; an empty category keeps the plan on the top-level list. A plan
// is on sale unless Disabled is set, which keeps legacy rows (saved before the
// flag existed) on sale.
type ShopPlan struct {
	Id        string `json:"id"`
	Category  string `json:"category,omitempty"`
	TrafficGB int64  `json:"trafficGb"`
	Days      int    `json:"days"`
	Price     int64  `json:"price"`
	Disabled  bool   `json:"disabled,omitempty"`
	// Stock caps how many copies may be sold; 0 means unlimited, so plans saved
	// before stock existed keep selling. The copies sold are counted from the
	// approved orders rather than stored here, so the limit cannot drift.
	Stock int `json:"stock,omitempty"`
	// PerBuyer caps how many copies one buyer may buy; 0 means no cap. It is
	// counted from their orders, so cancelling one frees the slot again.
	PerBuyer int `json:"perBuyer,omitempty"`
	// SellFrom and SellUntil schedule the plan on the shelf. A zero boundary is an
	// open side, so the owner sets only the one they need; both zero sells always.
	SellFrom  int64 `json:"sellFrom,omitempty"`
	SellUntil int64 `json:"sellUntil,omitempty"`
	// Note is a short selling line the buyer reads under the plan in the list and
	// on the payment screen, for what the numbers do not say: speed, devices,
	// support.
	Note string `json:"note,omitempty"`
}

// Limited reports whether the plan has a stock cap at all.
func (p ShopPlan) Limited() bool { return p.Stock > 0 }

// Remaining is the copies left to sell. Open orders are subtracted too, so two
// buyers cannot both take the last copy. Unlimited plans answer -1.
func (p ShopPlan) Remaining(sold, open int) int {
	if !p.Limited() {
		return -1
	}
	remaining := p.Stock - sold - open
	if remaining < 0 {
		return 0
	}
	return remaining
}

// Active reports whether buyers may order this plan.
func (p ShopPlan) Active() bool { return !p.Disabled }

// OnSale reports whether the plan is both enabled and inside its sell window at
// the given moment. A zero boundary is open, so a plan with no window is always
// on sale.
func (p ShopPlan) OnSale(now int64) bool {
	if p.Disabled {
		return false
	}
	if p.SellFrom > 0 && now < p.SellFrom {
		return false
	}
	if p.SellUntil > 0 && now >= p.SellUntil {
		return false
	}
	return true
}

// StartsLater reports whether the plan is only waiting for its window to open,
// so the bot can say so instead of pretending the plan does not exist.
func (p ShopPlan) StartsLater(now int64) bool {
	return !p.Disabled && p.SellFrom > 0 && now < p.SellFrom
}

// Ended reports whether the plan's window has closed, so the owner's list can
// say why an enabled package stopped selling.
func (p ShopPlan) Ended(now int64) bool {
	return !p.Disabled && p.SellUntil > 0 && now >= p.SellUntil
}

// ActivePlans keeps the plans on sale at this moment, in their stored order.
func ActivePlans(plans []ShopPlan, now int64) []ShopPlan {
	out := make([]ShopPlan, 0, len(plans))
	for _, plan := range plans {
		if plan.OnSale(now) {
			out = append(out, plan)
		}
	}
	return out
}

// Title is the short human label used on order snapshots and bot buttons.
func (p ShopPlan) Title() string { return fmt.Sprintf("%dGB/%dd", p.TrafficGB, p.Days) }

// ShopSettings is everything about the shop that is not a plan: whether it is
// open, where buyers pay, and which inbounds deliver the config.
type ShopSettings struct {
	Enable     bool   `json:"enable"`
	CardNumber string `json:"cardNumber"`
	CardHolder string `json:"cardHolder"`
	InboundIds []int  `json:"inboundIds"`
	// WalletEnable opens the buyer wallet. MinTopup is the smallest charge
	// accepted; CashbackPercent is the share of an approved order credited back.
	WalletEnable    bool  `json:"walletEnable"`
	MinTopup        int64 `json:"minTopup"`
	CashbackPercent int   `json:"cashbackPercent"`
	// WalletAutoDeliver delivers a balance-paid order without waiting for an
	// admin, because the money has already arrived.
	WalletAutoDeliver bool `json:"walletAutoDeliver"`
	// LowStockThreshold alerts the admins when a limited plan is nearly sold out.
	LowStockThreshold int `json:"lowStockThreshold"`
	// BlockedBuyers lists the Telegram ids the shop refuses.
	BlockedBuyers []int64 `json:"blockedBuyers"`
	// TrialEnable offers one free package per buyer; TrialTrafficGB and
	// TrialDays size it and must both be set for the offer to appear.
	TrialEnable    bool  `json:"trialEnable"`
	TrialTrafficGB int64 `json:"trialTrafficGb"`
	TrialDays      int   `json:"trialDays"`
	// RenewEnable puts a renewal button on a delivered order. RenewMode picks how
	// the plan's traffic joins the client: ShopRenewAdd keeps the remainder,
	// ShopRenewReset starts the plan's amount again.
	RenewEnable bool   `json:"renewEnable"`
	RenewMode   string `json:"renewMode"`
	// ReferralEnable pays the buyer who invited a new customer; the reward is
	// measured by ReferralMode over the invited buyer's first approved order.
	ReferralEnable        bool   `json:"referralEnable"`
	ReferralMode          string `json:"referralMode"`
	ReferralPercent       int    `json:"referralPercent"`
	ReferralFixed         int64  `json:"referralFixed"`
	ReferralNewUserCredit int64  `json:"referralNewUserCredit"`
	// ReminderEnable warns a buyer whose config is nearly used up or close to
	// expiring. The two thresholds are independent and 0 turns each one off.
	ReminderEnable         bool `json:"reminderEnable"`
	ReminderTrafficPercent int  `json:"reminderTrafficPercent"`
	ReminderExpiryDays     int  `json:"reminderExpiryDays"`
	// LoyaltyEnable takes a share off every purchase of a repeat buyer. The
	// threshold counts their approved orders, so the discount starts with the
	// purchase after that many.
	LoyaltyEnable  bool `json:"loyaltyEnable"`
	LoyaltyOrders  int  `json:"loyaltyOrders"`
	LoyaltyPercent int  `json:"loyaltyPercent"`
	// TopupBonusPercent pays a share of an approved deposit as extra balance,
	// starting at TopupBonusMin and never above TopupBonusMax when that is set.
	TopupBonusPercent int   `json:"topupBonusPercent"`
	TopupBonusMin     int64 `json:"topupBonusMin"`
	TopupBonusMax     int64 `json:"topupBonusMax"`
	// UnpaidHours cancels an order whose receipt never arrived, so a forgotten
	// checkout cannot block the buyer's next purchase forever; 0 never expires.
	UnpaidHours int `json:"unpaidHours"`
	// ReceiptNudgeMinutes reminds a buyer who opened a checkout but has not sent
	// the receipt yet. It runs once per order; 0 turns the reminder off.
	ReceiptNudgeMinutes int `json:"receiptNudgeMinutes"`
	// ChannelGateEnable makes joining ChannelGateID a condition of ordering, so
	// one-time offers cannot be farmed by throwaway accounts. A check Telegram
	// cannot answer lets the buyer through: a bot without the channel's admin
	// rights must not close the shop.
	ChannelGateEnable bool   `json:"channelGateEnable"`
	ChannelGateID     string `json:"channelGateId"`
	ChannelGateLink   string `json:"channelGateLink"`
	// SaleEnable takes SalePercent off every plan between the two boundaries.
	// A zero boundary is open-ended, so the admin sets only the side they need,
	// and 0 percent turns the sale into a no-op without losing the window.
	SaleEnable   bool  `json:"saleEnable"`
	SalePercent  int   `json:"salePercent"`
	SaleStartsAt int64 `json:"saleStartsAt"`
	SaleEndsAt   int64 `json:"saleEndsAt"`
	// ReportEnable sends the admins a daily summary at ReportHour, measured on
	// the server clock so the owner sees the day they are actually working in.
	ReportEnable bool `json:"reportEnable"`
	ReportHour   int  `json:"reportHour"`
	// PaymentNote is an extra line under the card on the payment screens, and
	// SupportLink is where the help button sends a buyer. Both are optional.
	PaymentNote string `json:"paymentNote"`
	SupportLink string `json:"supportLink"`
	// TopupPresets are quick wallet amounts the buyer taps instead of typing.
	TopupPresets []int64 `json:"topupPresets"`
	// RejectReasons are the owner's canned notes for a refused order. The bot
	// offers them as buttons, so one tap both rejects and explains.
	RejectReasons []string `json:"rejectReasons"`
	// DeliverNotes are the owner's canned notes for a delivered order: a welcome
	// line, a usage rule, the support handle. The bot offers them on approval.
	DeliverNotes []string `json:"deliverNotes"`
	// FeedbackEnable asks the buyer how the purchase went once it is delivered,
	// FeedbackDelayHours later. The answer is one tap, so it costs them nothing.
	FeedbackEnable     bool `json:"feedbackEnable"`
	FeedbackDelayHours int  `json:"feedbackDelayHours"`
	// PaygEnable opens pay-as-you-go: the buyer picks traffic and days, the price
	// comes from the three amounts below, and the order rides the normal path.
	PaygEnable      bool  `json:"paygEnable"`
	PaygBasePrice   int64 `json:"paygBasePrice"`
	PaygPricePerGB  int64 `json:"paygPricePerGb"`
	PaygPricePerDay int64 `json:"paygPricePerDay"`
	PaygRoundTo     int64 `json:"paygRoundTo"`
	PaygMinGB       int64 `json:"paygMinGb"`
	PaygMaxGB       int64 `json:"paygMaxGb"`
	PaygGBStep      int64 `json:"paygGbStep"`
	PaygMinDays     int   `json:"paygMinDays"`
	PaygMaxDays     int   `json:"paygMaxDays"`
	PaygDayStep     int   `json:"paygDayStep"`
	PaygPerBuyer    int   `json:"paygPerBuyer"`
	// PaygPresets holds the buyer's quick packages; SaveSettings encodes them as
	// JSON into the row and GetConfig decodes them back.
	PaygPresets []ShopPaygPreset `json:"paygPresets"`
	// PaygNote is an optional line the buyer reads on the PAYG screen.
	PaygNote string `json:"paygNote"`
	// Store branding shown in the bot.
	BrandName    string `json:"brandName"`
	BrandTagline string `json:"brandTagline"`
	// TermsEnable requires accepting TermsText before using the bot/shop.
	TermsEnable bool   `json:"termsEnable"`
	TermsText   string `json:"termsText"`
	// Add-existing-account switches, kept separate so either can be turned off.
	AddExistingEnable         bool `json:"addExistingEnable"`
	AddExistingUsernameEnable bool `json:"addExistingUsernameEnable"`
	// Channel advertising banner shown on the bot's welcome screen.
	AdEnable     bool   `json:"adEnable"`
	AdText       string `json:"adText"`
	AdButtonText string `json:"adButtonText"`
	AdButtonURL  string `json:"adButtonUrl"`
	// ExpiredCleanupEnable deletes clients whose expiry passed more than
	// ExpiredCleanupDays days ago.
	ExpiredCleanupEnable bool `json:"expiredCleanupEnable"`
	ExpiredCleanupDays   int  `json:"expiredCleanupDays"`
}

// ShopConfig is the settings with the plans decoded. The bot edits this exact
// shape, so the panel and the bot can never drift apart.
type ShopConfig struct {
	ShopSettings
	Plans []ShopPlan `json:"plans"`
	// ReportLastAt is when the daily summary last went out. It is not part of the
	// settings the panel saves, because only the sender may move it.
	ReportLastAt int64 `json:"reportLastAt"`
}

// ShopStats powers the panel's summary cards without loading every order.
type ShopStats struct {
	Orders      int64 `json:"orders"`
	Pending     int64 `json:"pending"`
	Approved    int64 `json:"approved"`
	Rejected    int64 `json:"rejected"`
	Revenue     int64 `json:"revenue"`
	Plans       int   `json:"plans"`
	ActivePlans int   `json:"activePlans"`
	Categories  int   `json:"categories"`
}

const shopConfigRowID = 1

// ShopTrialPlanID is the plan id a free trial order carries; no real plan can
// have it, so a trial is never confused with a purchase.
const ShopTrialPlanID = "trial"

// Renewal modes. Add carries the unused traffic into the new period, which is
// what a buyer expects from a renewal; reset starts the plan's amount over.
const (
	ShopRenewAdd   = "add"
	ShopRenewReset = "reset"
)

// Referral reward modes. Percent pays a share of the invited buyer's first
// order; fixed pays the same amount whatever that order cost.
const (
	ShopReferralPercent = "percent"
	ShopReferralFixed   = "fixed"
	// ShopReferralBoth pays the fixed amount plus the percent share.
	ShopReferralBoth = "both"
)

// shopMaxReward bounds a fixed reward or a welcome balance, matching the range
// the panel form accepts so a typo cannot promise an absurd amount.
const shopMaxReward = 1_000_000_000

// Plan limits match the panel form and reject a value the bot would otherwise
// sell as a nonsense package.
const (
	shopMaxCategoryLen = 64
	shopMaxTrafficGB   = 10000
	shopMaxDays        = 3650
	shopMaxStock       = 100000
	shopMaxPerBuyer    = 1000
	// shopMaxChannelLinkLen bounds the invite link a buyer is shown.
	shopMaxChannelLinkLen = 256
	// shopMaxSalePercent keeps a storewide sale from reaching zero or below.
	shopMaxSalePercent = 90
	// shopMaxPaymentNoteLen keeps the note one readable paragraph above the card.
	shopMaxPaymentNoteLen = 300
	// shopMaxSupportLinkLen matches the other links the bot sends.
	shopMaxSupportLinkLen = 256
	// shopMaxTopupPresets bounds the quick amounts the wallet offers.
	shopMaxTopupPresets = 5
	// shopMaxRejectReasons bounds the canned notes an admin can keep, because the
	// bot turns each one into a button under a single order.
	shopMaxRejectReasons = 6
	// shopMaxRejectReasonText keeps a canned note short enough to read on a
	// button, which is where the bot shows it.
	shopMaxRejectReasonText = 60
	// shopMaxRejectReasonLen bounds a typed reason on the panel, which the buyer
	// reads as a paragraph under the cancellation.
	shopMaxRejectReasonLen = 300
	// shopMaxDeliverNotes and shopMaxDeliverNoteText mirror the rejection limits:
	// the bot turns each note into one button on the approval screen.
	shopMaxDeliverNotes    = 6
	shopMaxDeliverNoteText = 60
	// shopMaxDeliverNoteLen bounds a typed delivery note, which the buyer reads
	// under their links.
	shopMaxDeliverNoteLen = 300
	// shopMaxFeedbackDelayHours caps the wait before asking for feedback at 30
	// days: a query about a month-old purchase is noise, not a review.
	shopMaxFeedbackDelayHours = 720
	// shopMaxPlanNoteLen keeps a plan's selling line to one sentence under the
	// price, where the buyer actually reads it.
	shopMaxPlanNoteLen = 120
)

var (
	// ErrShopOrderPending stops a buyer from stacking unpaid orders.
	ErrShopOrderPending = errors.New("a shop order is already pending for this user")
	// ErrShopOrderNotPending refuses to act on an order an admin already handled.
	ErrShopOrderNotPending = errors.New("this shop order is not pending")
	// ErrShopNoInbound refuses delivery when no inbound is configured to sell.
	ErrShopNoInbound = errors.New("no inbound is selected for the shop")
	// ErrShopPlanNotFound names a plan id that no longer exists.
	ErrShopPlanNotFound = errors.New("shop plan not found")
	// ErrShopPlanDuplicate rejects a second package with the same category,
	// traffic and duration: two identical buttons would only confuse buyers.
	ErrShopPlanDuplicate = errors.New("a plan with this category, traffic and duration already exists")
	// ErrShopPlanCategory rejects a category longer than the column allows.
	ErrShopPlanCategory = errors.New("the plan category is too long")
	// ErrShopPlanTraffic and friends describe an invalid numeric field.
	ErrShopPlanTraffic = errors.New("traffic must be a whole number of gigabytes, 1 or more")
	ErrShopPlanDays    = errors.New("duration must be a whole number of days, 1 or more")
	ErrShopPlanPrice   = errors.New("price must be a whole number, 0 or more")
	ErrShopPlanStock   = errors.New("stock must be 0 for unlimited, or a whole number of copies up to 100000")
	// ErrShopPlanPerBuyer bounds how many copies one buyer may hold.
	ErrShopPlanPerBuyer = errors.New("the per-buyer limit must be 0 for unlimited, or a whole number up to 1000")
	// ErrShopPlanWindow refuses a sell window that ends before it starts, or a
	// boundary that is not a real timestamp.
	ErrShopPlanWindow = errors.New("the sell window must end after it starts, or stay open")
	// ErrShopPlanNote refuses a selling line longer than the one the buyer reads
	// under the plan.
	ErrShopPlanNote = errors.New("the plan note must be at most 120 characters")
	// ErrShopPlanOffSale refuses an order for a plan outside its sell window, so a
	// keyboard sent before the window closed cannot still buy.
	ErrShopPlanOffSale = errors.New("this plan is not on sale right now")
	// ErrShopPerBuyerLimit refuses an order past the plan's per-buyer cap.
	ErrShopPerBuyerLimit = errors.New("this buyer already reached the limit for this plan")
	// ErrShopTrialOff refuses a trial the admin has not configured yet.
	ErrShopTrialOff = errors.New("the free trial is not configured")
	// ErrShopTrialUsed stops a buyer from taking the free trial twice.
	ErrShopTrialUsed = errors.New("this buyer already took the free trial")
	// ErrShopClosed refuses a trial while the whole shop is switched off.
	ErrShopClosed = errors.New("the shop is closed")
	// ErrShopRenewOff refuses a renewal the admin switched off.
	ErrShopRenewOff = errors.New("renewal is switched off")
	// ErrShopRenewMode rejects a renewal mode the shop does not know.
	ErrShopRenewMode = errors.New("renew mode must be add or reset")
	// ErrShopOrderNotFound names an order id that is gone.
	ErrShopOrderNotFound = errors.New("shop order not found")
	// ErrShopReferralMode rejects a reward mode the shop does not know.
	ErrShopReferralMode = errors.New("referral mode must be percent, fixed or both")
	// ErrShopReferralPercent bounds the share of an order a referral may pay.
	ErrShopReferralPercent = errors.New("referral percent must be a whole number from 0 to 100")
	// ErrShopReferralAmount bounds a fixed reward or a welcome balance.
	ErrShopReferralAmount = errors.New("referral amount must be 0 or a whole number up to 1000000000")
	// ErrShopReferralOff refuses a referral claim while the switch is off.
	ErrShopReferralOff = errors.New("the referral programme is switched off")
	// ErrShopReferralSelf refuses a buyer inviting themselves.
	ErrShopReferralSelf = errors.New("a buyer cannot invite themselves")
	// ErrShopReferralNoBuyer refuses an inviter who never bought anything, so a
	// chain of empty accounts cannot mint balance.
	ErrShopReferralNoBuyer = errors.New("the inviter has not bought anything yet")
	// ErrShopReferralZero refuses to switch the programme on with no reward to
	// pay, which would offer a link that does nothing.
	ErrShopReferralZero = errors.New("a referral reward needs a percent or a fixed amount")
	// ErrShopReferralWallet refuses a reward the shop cannot store.
	ErrShopReferralWallet = errors.New("the referral programme needs the wallet")
	// ErrShopReminderPercent bounds the traffic warning threshold.
	ErrShopReminderPercent = errors.New("the reminder percent must be a whole number from 0 to 99")
	// ErrShopReminderDays bounds the expiry warning window.
	ErrShopReminderDays = errors.New("the expiry reminder must be 0 or a whole number of days up to 60")
	// ErrShopReminderZero refuses a reminder programme with neither threshold.
	ErrShopReminderZero = errors.New("a reminder needs a traffic percent or an expiry window")
	// ErrShopLoyaltyOrders bounds the repeat-buyer threshold.
	ErrShopLoyaltyOrders = errors.New("loyalty orders must be a whole number from 1 to 1000")
	// ErrShopLoyaltyPercent bounds the repeat-buyer share.
	ErrShopLoyaltyPercent = errors.New("loyalty percent must be a whole number from 1 to 90")
	// ErrShopTopupBonusPercent bounds the share added to an approved deposit.
	ErrShopTopupBonusPercent = errors.New("the top-up bonus percent must be a whole number from 0 to 100")
	// ErrShopTopupBonusAmount bounds the deposit threshold and the bonus cap.
	ErrShopTopupBonusAmount = errors.New("the top-up bonus minimum and cap must be 0 or a whole number up to 1000000000")
	// ErrShopUnpaidHours bounds how long an unpaid order may stay open.
	ErrShopUnpaidHours = errors.New("the unpaid order timeout must be 0 or a whole number of hours up to 720")
	// ErrShopReceiptNudge bounds how long the shop waits before reminding a buyer
	// to send the receipt.
	ErrShopReceiptNudge = errors.New("the receipt reminder must be 0 or a whole number of minutes up to 1440")
	// ErrShopChannelGate refuses a gate without a channel to join, or a channel
	// or link the bot could not use.
	ErrShopChannelGate = errors.New("the channel gate needs an @username or numeric chat id and a link of at most 256 characters")
	// ErrShopSale refuses a sale rate outside 0 to 90 percent, a negative or
	// backwards window, or a switched-on sale with no rate.
	ErrShopSale = errors.New("the sale needs a rate from 1 to 90 percent and an end after its start")
	// ErrShopReportHour bounds the daily report to a real hour of the day.
	ErrShopReportHour = errors.New("the daily report hour must be a whole number from 0 to 23")
	// ErrShopPaymentNote refuses a payment note longer than a readable paragraph.
	ErrShopPaymentNote = errors.New("the payment note must be at most 300 characters")
	// ErrShopSupportLink refuses a help link Telegram would not open, so the
	// button always works instead of failing silently in the chat.
	ErrShopSupportLink = errors.New("the support link must be an http, https or tg URL of at most 256 characters")
	// ErrShopTopupPresets refuses too many quick amounts, or one the wallet would
	// reject at the tap, which would look like a broken button.
	ErrShopTopupPresets = errors.New("the wallet takes at most 5 quick amounts, each at least the minimum deposit and within the charge limit")
	// ErrShopRejectReasons refuses more canned notes than the order screen can
	// show, or one long enough to break the button it becomes.
	ErrShopRejectReasons = errors.New("the shop takes at most 6 rejection reasons of at most 60 characters each")
	// ErrShopRejectReason refuses a typed rejection note past a readable paragraph.
	ErrShopRejectReason = errors.New("the rejection reason must be at most 300 characters")
	// ErrShopDeliverNotes refuses more delivery notes than the approval screen can
	// show, or one long enough to break the button it becomes.
	ErrShopDeliverNotes = errors.New("the shop takes at most 6 delivery notes of at most 60 characters each")
	// ErrShopDeliverNote refuses a typed delivery note past a readable paragraph.
	ErrShopDeliverNote = errors.New("the delivery note must be at most 300 characters")
	// ErrShopFeedbackDelay refuses a wait outside an hour to thirty days, so a
	// switched-on feedback request always has a sensible moment to go out.
	ErrShopFeedbackDelay = errors.New("the feedback delay must be from 1 to 720 hours")
	// ErrShopFeedbackRating refuses an answer other than up or down.
	ErrShopFeedbackRating = errors.New("the feedback rating must be up or down")
)

// shopOrderMu makes the pending check and the insert one step: two taps that
// arrive together must not both pass the check.
var shopOrderMu sync.Mutex

// shopConfigMu serialises the read-modify-write of the single settings row.
// Settings and plans live in different columns of that row, so two writers that
// each saved the whole row would silently undo one another.
var shopConfigMu sync.Mutex

// DefaultShopPlans are the sample packages a fresh test database can order.
func DefaultShopPlans() []ShopPlan {
	return []ShopPlan{
		{Id: "30gb-30d", TrafficGB: 30, Days: 30, Price: 120000},
		{Id: "60gb-30d", TrafficGB: 60, Days: 30, Price: 200000},
		{Id: "100gb-60d", TrafficGB: 100, Days: 60, Price: 350000},
	}
}

// GetConfig returns the stored settings and plans. A fresh panel is a disabled
// empty shop; nothing is invented that the admin did not create.
func (s *ShopService) GetConfig() (*ShopConfig, error) {
	cfg := &ShopConfig{
		ShopSettings: ShopSettings{InboundIds: []int{}},
		Plans:        []ShopPlan{},
	}
	db := database.GetDB()
	if db == nil {
		return cfg, nil
	}
	row := model.ShopConfig{}
	if err := db.First(&row, "id = ?", shopConfigRowID).Error; err != nil {
		if database.IsNotFound(err) {
			return cfg, nil
		}
		return nil, err
	}
	cfg.Enable = row.Enable
	cfg.CardNumber = row.CardNumber
	cfg.CardHolder = row.CardHolder
	cfg.InboundIds = decodeShopInboundIDs(row)
	cfg.Plans = decodeShopPlans(row.Plans)
	cfg.WalletEnable = row.WalletEnable
	cfg.MinTopup = row.MinTopup
	cfg.CashbackPercent = row.CashbackPercent
	cfg.WalletAutoDeliver = row.WalletAutoDeliver
	cfg.LowStockThreshold = row.LowStockThreshold
	cfg.BlockedBuyers = decodeShopBlockedBuyers(row.BlockedBuyers)
	cfg.TrialEnable = row.TrialEnable
	cfg.TrialTrafficGB = row.TrialTrafficGB
	cfg.TrialDays = row.TrialDays
	cfg.RenewEnable = row.RenewEnable
	cfg.RenewMode = row.RenewMode
	if cfg.RenewMode == "" {
		cfg.RenewMode = ShopRenewAdd
	}
	cfg.ReferralEnable = row.ReferralEnable
	cfg.ReferralMode = row.ReferralMode
	if cfg.ReferralMode == "" {
		cfg.ReferralMode = ShopReferralPercent
	}
	cfg.ReferralPercent = row.ReferralPercent
	cfg.ReferralFixed = row.ReferralFixed
	cfg.ReferralNewUserCredit = row.ReferralNewUserCredit
	cfg.ReminderEnable = row.ReminderEnable
	cfg.ReminderTrafficPercent = row.ReminderTrafficPercent
	cfg.ReminderExpiryDays = row.ReminderExpiryDays
	cfg.LoyaltyEnable = row.LoyaltyEnable
	cfg.LoyaltyOrders = row.LoyaltyOrders
	cfg.LoyaltyPercent = row.LoyaltyPercent
	cfg.TopupBonusPercent = row.TopupBonusPercent
	cfg.TopupBonusMin = row.TopupBonusMin
	cfg.TopupBonusMax = row.TopupBonusMax
	cfg.UnpaidHours = row.UnpaidHours
	cfg.ReceiptNudgeMinutes = row.ReceiptNudgeMinutes
	cfg.ChannelGateEnable = row.ChannelGateEnable
	cfg.ChannelGateID = row.ChannelGateID
	cfg.ChannelGateLink = row.ChannelGateLink
	cfg.SaleEnable = row.SaleEnable
	cfg.SalePercent = row.SalePercent
	cfg.SaleStartsAt = row.SaleStartsAt
	cfg.SaleEndsAt = row.SaleEndsAt
	cfg.ReportEnable = row.ReportEnable
	cfg.ReportHour = row.ReportHour
	cfg.ReportLastAt = row.ReportLastAt
	cfg.PaymentNote = row.PaymentNote
	cfg.SupportLink = row.SupportLink
	cfg.TopupPresets = decodeShopTopupPresets(row.TopupPresets)
	cfg.RejectReasons = decodeShopRejectReasons(row.RejectReasons)
	cfg.DeliverNotes = decodeShopDeliverNotes(row.DeliverNotes)
	cfg.FeedbackEnable = row.FeedbackEnable
	cfg.FeedbackDelayHours = row.FeedbackDelayHours
	cfg.PaygEnable = row.PaygEnable
	cfg.PaygBasePrice = row.PaygBasePrice
	cfg.PaygPricePerGB = row.PaygPricePerGB
	cfg.PaygPricePerDay = row.PaygPricePerDay
	cfg.PaygRoundTo = row.PaygRoundTo
	cfg.PaygMinGB = row.PaygMinGB
	cfg.PaygMaxGB = row.PaygMaxGB
	cfg.PaygGBStep = row.PaygGBStep
	cfg.PaygMinDays = row.PaygMinDays
	cfg.PaygMaxDays = row.PaygMaxDays
	cfg.PaygDayStep = row.PaygDayStep
	cfg.PaygPerBuyer = row.PaygPerBuyer
	cfg.PaygPresets = decodeShopPaygPresets(row.PaygPresets)
	cfg.PaygNote = row.PaygNote
	cfg.BrandName = row.BrandName
	cfg.BrandTagline = row.BrandTagline
	cfg.TermsEnable = row.TermsEnable
	cfg.TermsText = row.TermsText
	cfg.AddExistingEnable = row.AddExistingEnable
	cfg.AddExistingUsernameEnable = row.AddExistingUsernameEnable
	cfg.AdEnable = row.AdEnable
	cfg.AdText = row.AdText
	cfg.AdButtonText = row.AdButtonText
	cfg.AdButtonURL = row.AdButtonURL
	cfg.ExpiredCleanupEnable = row.ExpiredCleanupEnable
	cfg.ExpiredCleanupDays = row.ExpiredCleanupDays
	normalizeShopPaygDefaults(&cfg.ShopSettings)
	return cfg, nil
}

// SaveSettings writes only the settings columns, so saving the payment details
// cannot overwrite a plan the admin added in another tab.
func (s *ShopService) SaveSettings(settings ShopSettings) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	settings.CardNumber = strings.TrimSpace(settings.CardNumber)
	settings.CardHolder = strings.TrimSpace(settings.CardHolder)
	settings.InboundIds = normalizeInboundIDs(settings.InboundIds)
	if settings.MinTopup < 0 {
		return errors.New("the minimum wallet top-up cannot be negative")
	}
	if settings.CashbackPercent < 0 || settings.CashbackPercent > 100 {
		return errors.New("cashback must be between 0 and 100 percent")
	}
	if settings.LowStockThreshold < 0 {
		return errors.New("the low-stock threshold cannot be negative")
	}
	settings.BlockedBuyers = normalizeBlockedBuyers(settings.BlockedBuyers)
	blockedJSON, err := json.Marshal(settings.BlockedBuyers)
	if err != nil {
		return err
	}
	if settings.TrialTrafficGB < 0 || settings.TrialTrafficGB > shopMaxTrafficGB {
		return ErrShopPlanTraffic
	}
	if settings.TrialDays < 0 || settings.TrialDays > shopMaxDays {
		return ErrShopPlanDays
	}
	// An enabled switch with no size would advertise a trial nobody can take, so
	// the pair is required only while the trial is on; the values stay stored
	// when it is turned off.
	if settings.TrialEnable && (settings.TrialTrafficGB < 1 || settings.TrialDays < 1) {
		return ErrShopTrialOff
	}
	// An empty mode is what a legacy row (or a form that never sent the field)
	// carries; it means the default, not an error.
	settings.RenewMode = strings.TrimSpace(settings.RenewMode)
	if settings.RenewMode == "" {
		settings.RenewMode = ShopRenewAdd
	}
	if settings.RenewMode != ShopRenewAdd && settings.RenewMode != ShopRenewReset {
		return ErrShopRenewMode
	}
	// A referral pays into the wallet, so the two either work together or the
	// programme stays off; a reward with no reward amount is a dead-end link.
	settings.ReferralMode = strings.TrimSpace(settings.ReferralMode)
	if settings.ReferralMode == "" {
		settings.ReferralMode = ShopReferralPercent
	}
	if settings.ReferralMode != ShopReferralPercent && settings.ReferralMode != ShopReferralFixed &&
		settings.ReferralMode != ShopReferralBoth {
		return ErrShopReferralMode
	}
	if settings.ReferralPercent < 0 || settings.ReferralPercent > 100 {
		return ErrShopReferralPercent
	}
	if settings.ReferralFixed < 0 || settings.ReferralFixed > shopMaxReward {
		return ErrShopReferralAmount
	}
	if settings.ReferralNewUserCredit < 0 || settings.ReferralNewUserCredit > shopMaxReward {
		return ErrShopReferralAmount
	}
	if settings.ReferralEnable {
		if !settings.WalletEnable {
			return ErrShopReferralWallet
		}
		reward := settings.ReferralFixed
		switch settings.ReferralMode {
		case ShopReferralPercent:
			reward = int64(settings.ReferralPercent)
		case ShopReferralBoth:
			reward = settings.ReferralFixed + int64(settings.ReferralPercent)
		}
		if reward <= 0 {
			return ErrShopReferralZero
		}
	}
	if settings.ReminderTrafficPercent < 0 || settings.ReminderTrafficPercent > 99 {
		return ErrShopReminderPercent
	}
	if settings.ReminderExpiryDays < 0 || settings.ReminderExpiryDays > 60 {
		return ErrShopReminderDays
	}
	if settings.ReminderEnable &&
		settings.ReminderTrafficPercent == 0 && settings.ReminderExpiryDays == 0 {
		return ErrShopReminderZero
	}
	// A loyalty discount is a share of the price after a number of purchases, so
	// both bounds matter: 0 orders would reward a first-time buyer and 100% would
	// give the store away.
	if settings.LoyaltyPercent < 0 || settings.LoyaltyPercent > 90 {
		return ErrShopLoyaltyPercent
	}
	if settings.LoyaltyOrders < 0 || settings.LoyaltyOrders > 1000 {
		return ErrShopLoyaltyOrders
	}
	if settings.LoyaltyEnable && settings.LoyaltyPercent <= 0 {
		return ErrShopLoyaltyPercent
	}
	if settings.LoyaltyEnable && settings.LoyaltyOrders < 1 {
		return ErrShopLoyaltyOrders
	}
	// A deposit bonus is money the shop gives away, so its share is capped at a
	// full refund and its two amounts stay in the same range as every price.
	if settings.TopupBonusPercent < 0 || settings.TopupBonusPercent > 100 {
		return ErrShopTopupBonusPercent
	}
	if settings.TopupBonusMin < 0 || settings.TopupBonusMin > shopMaxReward {
		return ErrShopTopupBonusAmount
	}
	if settings.TopupBonusMax < 0 || settings.TopupBonusMax > shopMaxReward {
		return ErrShopTopupBonusAmount
	}
	if settings.UnpaidHours < 0 || settings.UnpaidHours > 720 {
		return ErrShopUnpaidHours
	}
	if settings.ReceiptNudgeMinutes < 0 || settings.ReceiptNudgeMinutes > 1440 {
		return ErrShopReceiptNudge
	}
	channel, ok := normalizeShopChannelID(settings.ChannelGateID)
	if !ok {
		return ErrShopChannelGate
	}
	settings.ChannelGateID = channel
	settings.ChannelGateLink = strings.TrimSpace(settings.ChannelGateLink)
	if settings.ChannelGateEnable && settings.ChannelGateID == "" {
		return ErrShopChannelGate
	}
	if len(settings.ChannelGateLink) > shopMaxChannelLinkLen {
		return ErrShopChannelGate
	}
	if settings.SalePercent < 0 || settings.SalePercent > shopMaxSalePercent {
		return ErrShopSale
	}
	if settings.SaleStartsAt < 0 || settings.SaleEndsAt < 0 {
		return ErrShopSale
	}
	if settings.SaleStartsAt > 0 && settings.SaleEndsAt > 0 && settings.SaleEndsAt <= settings.SaleStartsAt {
		return ErrShopSale
	}
	// An enabled sale with no rate would be a silent no-op the admin cannot see;
	// refusing it makes the mistake visible in the panel.
	if settings.SaleEnable && settings.SalePercent <= 0 {
		return ErrShopSale
	}
	if settings.ReportHour < 0 || settings.ReportHour > 23 {
		return ErrShopReportHour
	}
	settings.PaymentNote = strings.TrimSpace(settings.PaymentNote)
	if len([]rune(settings.PaymentNote)) > shopMaxPaymentNoteLen {
		return ErrShopPaymentNote
	}
	settings.SupportLink = strings.TrimSpace(settings.SupportLink)
	if !validShopSupportLink(settings.SupportLink) {
		return ErrShopSupportLink
	}
	// The quick amounts are normalized first, so a duplicate or a stray zero in
	// the panel's tag field is not an error the admin has to hunt for.
	settings.TopupPresets = normalizeShopTopupPresets(settings.TopupPresets)
	if len(settings.TopupPresets) > shopMaxTopupPresets {
		return ErrShopTopupPresets
	}
	for _, preset := range settings.TopupPresets {
		if preset > shopMaxTopup || preset < settings.MinTopup {
			return ErrShopTopupPresets
		}
	}
	topupPresetsJSON, err := json.Marshal(settings.TopupPresets)
	if err != nil {
		return err
	}
	// A canned rejection note is normalized like the quick amounts, so repeated
	// or empty entries do not eat one of the six slots.
	settings.RejectReasons = normalizeShopRejectReasons(settings.RejectReasons)
	if len(settings.RejectReasons) > shopMaxRejectReasons {
		return ErrShopRejectReasons
	}
	for _, reason := range settings.RejectReasons {
		if len([]rune(reason)) > shopMaxRejectReasonText {
			return ErrShopRejectReasons
		}
	}
	rejectReasonsJSON, err := json.Marshal(settings.RejectReasons)
	if err != nil {
		return err
	}
	// Delivery notes follow the same shape: normalized, bounded, and stored as a
	// JSON list the bot can turn into buttons.
	settings.DeliverNotes = normalizeShopDeliverNotes(settings.DeliverNotes)
	if len(settings.DeliverNotes) > shopMaxDeliverNotes {
		return ErrShopDeliverNotes
	}
	for _, note := range settings.DeliverNotes {
		if len([]rune(note)) > shopMaxDeliverNoteText {
			return ErrShopDeliverNotes
		}
	}
	deliverNotesJSON, err := json.Marshal(settings.DeliverNotes)
	if err != nil {
		return err
	}
	// A switched-off question may keep a zero delay, but a switched-on one needs a
	// real wait, so the bot never asks on delivery itself.
	if settings.FeedbackEnable || settings.FeedbackDelayHours != 0 {
		if settings.FeedbackDelayHours < 1 || settings.FeedbackDelayHours > shopMaxFeedbackDelayHours {
			return ErrShopFeedbackDelay
		}
	}
	// Pay-as-you-go fields stay in range even while off so the admin can prepare
	// them; only the price floor waits until the service is switched on.
	if _, err := validateShopPaygSettings(&settings); err != nil {
		return err
	}
	paygPresetsJSON, err := json.Marshal(settings.PaygPresets)
	if err != nil {
		return err
	}
	// Branding and terms stay readable on a small phone screen.
	settings.BrandName = strings.TrimSpace(settings.BrandName)
	settings.BrandTagline = strings.TrimSpace(settings.BrandTagline)
	settings.TermsText = strings.TrimSpace(settings.TermsText)
	if len([]rune(settings.BrandName)) > 64 {
		return errors.New("brand name is too long (max 64 characters)")
	}
	if len([]rune(settings.BrandTagline)) > 200 {
		return errors.New("brand tagline is too long (max 200 characters)")
	}
	if len([]rune(settings.TermsText)) > 4000 {
		return errors.New("terms text is too long (max 4000 characters)")
	}
	if settings.TermsEnable && settings.TermsText == "" {
		return errors.New("terms text is required when terms are enabled")
	}
	settings.AdText = strings.TrimSpace(settings.AdText)
	settings.AdButtonText = strings.TrimSpace(settings.AdButtonText)
	settings.AdButtonURL = strings.TrimSpace(settings.AdButtonURL)
	if len([]rune(settings.AdText)) > 500 {
		return errors.New("advertisement text is too long (max 500 characters)")
	}
	if len([]rune(settings.AdButtonText)) > 64 {
		return errors.New("advertisement button text is too long (max 64 characters)")
	}
	if len(settings.AdButtonURL) > 300 {
		return errors.New("advertisement link is too long")
	}
	if settings.AdButtonURL != "" && !validShopSupportLink(settings.AdButtonURL) {
		return errors.New("advertisement link must start with http://, https:// or tg://")
	}
	if settings.ExpiredCleanupDays < 0 || settings.ExpiredCleanupDays > 3650 {
		return errors.New("expired cleanup days must be between 0 and 3650")
	}
	inboundIdsJSON, err := json.Marshal(settings.InboundIds)
	if err != nil {
		return err
	}
	firstInbound := 0
	if len(settings.InboundIds) > 0 {
		firstInbound = settings.InboundIds[0]
	}

	shopConfigMu.Lock()
	defer shopConfigMu.Unlock()
	if err := ensureShopConfigRow(db); err != nil {
		return err
	}
	return db.Model(&model.ShopConfig{}).
		Where("id = ?", shopConfigRowID).
		Updates(map[string]any{
			"enable":                       settings.Enable,
			"card_number":                  settings.CardNumber,
			"card_holder":                  settings.CardHolder,
			"inbound_id":                   firstInbound,
			"inbound_ids":                  string(inboundIdsJSON),
			"wallet_enable":                settings.WalletEnable,
			"min_topup":                    settings.MinTopup,
			"cashback_percent":             settings.CashbackPercent,
			"wallet_auto_deliver":          settings.WalletAutoDeliver,
			"low_stock_threshold":          settings.LowStockThreshold,
			"blocked_buyers":               string(blockedJSON),
			"trial_enable":                 settings.TrialEnable,
			"trial_traffic_gb":             settings.TrialTrafficGB,
			"trial_days":                   settings.TrialDays,
			"renew_enable":                 settings.RenewEnable,
			"renew_mode":                   settings.RenewMode,
			"referral_enable":              settings.ReferralEnable,
			"referral_mode":                settings.ReferralMode,
			"referral_percent":             settings.ReferralPercent,
			"referral_fixed":               settings.ReferralFixed,
			"referral_new_user_credit":     settings.ReferralNewUserCredit,
			"reminder_enable":              settings.ReminderEnable,
			"reminder_traffic_percent":     settings.ReminderTrafficPercent,
			"reminder_expiry_days":         settings.ReminderExpiryDays,
			"loyalty_enable":               settings.LoyaltyEnable,
			"loyalty_orders":               settings.LoyaltyOrders,
			"loyalty_percent":              settings.LoyaltyPercent,
			"topup_bonus_percent":          settings.TopupBonusPercent,
			"topup_bonus_min":              settings.TopupBonusMin,
			"topup_bonus_max":              settings.TopupBonusMax,
			"unpaid_hours":                 settings.UnpaidHours,
			"receipt_nudge_minutes":        settings.ReceiptNudgeMinutes,
			"channel_gate_enable":          settings.ChannelGateEnable,
			"channel_gate_id":              settings.ChannelGateID,
			"channel_gate_link":            settings.ChannelGateLink,
			"sale_enable":                  settings.SaleEnable,
			"sale_percent":                 settings.SalePercent,
			"sale_starts_at":               settings.SaleStartsAt,
			"sale_ends_at":                 settings.SaleEndsAt,
			"report_enable":                settings.ReportEnable,
			"report_hour":                  settings.ReportHour,
			"payment_note":                 settings.PaymentNote,
			"support_link":                 settings.SupportLink,
			"topup_presets":                string(topupPresetsJSON),
			"reject_reasons":               string(rejectReasonsJSON),
			"deliver_notes":                string(deliverNotesJSON),
			"feedback_enable":              settings.FeedbackEnable,
			"feedback_delay_hours":         settings.FeedbackDelayHours,
			"payg_enable":                  settings.PaygEnable,
			"payg_base_price":              settings.PaygBasePrice,
			"payg_price_per_gb":            settings.PaygPricePerGB,
			"payg_price_per_day":           settings.PaygPricePerDay,
			"payg_round_to":                settings.PaygRoundTo,
			"payg_min_gb":                  settings.PaygMinGB,
			"payg_max_gb":                  settings.PaygMaxGB,
			"payg_gb_step":                 settings.PaygGBStep,
			"payg_min_days":                settings.PaygMinDays,
			"payg_max_days":                settings.PaygMaxDays,
			"payg_day_step":                settings.PaygDayStep,
			"payg_per_buyer":               settings.PaygPerBuyer,
			"payg_presets":                 string(paygPresetsJSON),
			"payg_note":                    settings.PaygNote,
			"brand_name":                   settings.BrandName,
			"brand_tagline":                settings.BrandTagline,
			"terms_enable":                 settings.TermsEnable,
			"terms_text":                   settings.TermsText,
			"add_existing_enable":          settings.AddExistingEnable,
			"add_existing_username_enable": settings.AddExistingUsernameEnable,
			"ad_enable":                    settings.AdEnable,
			"ad_text":                      settings.AdText,
			"ad_button_text":               settings.AdButtonText,
			"ad_button_url":                settings.AdButtonURL,
			"expired_cleanup_enable":       settings.ExpiredCleanupEnable,
			"expired_cleanup_days":         settings.ExpiredCleanupDays,
		}).Error
}

// ListPlans returns every plan, disabled ones included; callers that sell must
// filter with Active.
func (s *ShopService) ListPlans() ([]ShopPlan, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	return cfg.Plans, nil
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

// CreatePlan appends one package and returns it with its generated id.
func (s *ShopService) CreatePlan(plan ShopPlan) (*ShopPlan, error) {
	plan, err := normalizeShopPlan(plan)
	if err != nil {
		return nil, err
	}

	shopConfigMu.Lock()
	defer shopConfigMu.Unlock()
	plans, err := s.loadPlans()
	if err != nil {
		return nil, err
	}
	if err := checkPlanClash(plans, plan, -1); err != nil {
		return nil, err
	}
	plan.Id = uniquePlanID(plans, plan)
	plans = append(plans, plan)
	if err := s.savePlans(plans); err != nil {
		return nil, err
	}
	return &plan, nil
}

// UpdatePlan replaces one plan's editable fields and keeps its id, so a button
// already sent to a buyer still names the same package.
func (s *ShopService) UpdatePlan(id string, plan ShopPlan) (*ShopPlan, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, ErrShopPlanNotFound
	}
	plan, err := normalizeShopPlan(plan)
	if err != nil {
		return nil, err
	}

	shopConfigMu.Lock()
	defer shopConfigMu.Unlock()
	plans, err := s.loadPlans()
	if err != nil {
		return nil, err
	}
	index := -1
	for i := range plans {
		if plans[i].Id == id {
			index = i
			break
		}
	}
	if index < 0 {
		return nil, ErrShopPlanNotFound
	}
	if err := checkPlanClash(plans, plan, index); err != nil {
		return nil, err
	}
	plan.Id = plans[index].Id
	plans[index] = plan
	if err := s.savePlans(plans); err != nil {
		return nil, err
	}
	return &plan, nil
}

// DeletePlan removes one package. Existing orders keep their snapshot, so the
// buyer's delivered config and price are unaffected.
func (s *ShopService) DeletePlan(id string) error {
	shopConfigMu.Lock()
	defer shopConfigMu.Unlock()
	plans, err := s.loadPlans()
	if err != nil {
		return err
	}
	next := make([]ShopPlan, 0, len(plans))
	found := false
	for _, plan := range plans {
		if plan.Id == id {
			found = true
			continue
		}
		next = append(next, plan)
	}
	if !found {
		return ErrShopPlanNotFound
	}
	return s.savePlans(next)
}

// MovePlan shifts one plan one place up or down in the saved list, which is the
// order the bot draws its buttons in. The edges are not an error: a tap on the
// first plan's up arrow simply leaves the list as it was.
func (s *ShopService) MovePlan(id string, up bool) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrShopPlanNotFound
	}
	shopConfigMu.Lock()
	defer shopConfigMu.Unlock()
	plans, err := s.loadPlans()
	if err != nil {
		return err
	}
	index := -1
	for i := range plans {
		if plans[i].Id == id {
			index = i
			break
		}
	}
	if index < 0 {
		return ErrShopPlanNotFound
	}
	target := index - 1
	if !up {
		target = index + 1
	}
	if target < 0 || target >= len(plans) {
		return nil
	}
	plans[index], plans[target] = plans[target], plans[index]
	return s.savePlans(plans)
}

// GetStats counts the orders and sums the approved revenue for the panel's
// summary cards.
func (s *ShopService) GetStats() (*ShopStats, error) {
	db := database.GetDB()
	if db == nil {
		return &ShopStats{}, nil
	}
	stats := &ShopStats{}
	countByStatus := func(status string) (int64, error) {
		var count int64
		err := db.Model(&model.ShopOrder{}).Where("status = ?", status).Count(&count).Error
		return count, err
	}
	var err error
	if err = db.Model(&model.ShopOrder{}).Count(&stats.Orders).Error; err != nil {
		return nil, err
	}
	if stats.Pending, err = countByStatus(model.ShopOrderPending); err != nil {
		return nil, err
	}
	if stats.Approved, err = countByStatus(model.ShopOrderApproved); err != nil {
		return nil, err
	}
	if stats.Rejected, err = countByStatus(model.ShopOrderRejected); err != nil {
		return nil, err
	}
	if err := db.Model(&model.ShopOrder{}).
		Where("status = ?", model.ShopOrderApproved).
		Select("COALESCE(SUM(price), 0)").
		Scan(&stats.Revenue).Error; err != nil {
		return nil, err
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	stats.Plans = len(cfg.Plans)
	for _, plan := range cfg.Plans {
		if plan.Active() {
			stats.ActivePlans++
		}
	}
	stats.Categories = len(ShopCategories(cfg.Plans))
	return stats, nil
}

// CreateOrder records one order at the plan's price.
func (s *ShopService) CreateOrder(tgUserID int64, plan ShopPlan, inboundIds []int) (*model.ShopOrder, error) {
	return s.CreateOrderWithDiscount(tgUserID, plan, inboundIds, "")
}

// CreateOrderWithDiscount records one order, applying a coupon when the buyer
// typed one. The order starts in awaiting_receipt: it only reaches an admin once
// the buyer sends a payment photo, which keeps unpaid orders out of the queue.
func (s *ShopService) CreateOrderWithDiscount(tgUserID int64, plan ShopPlan, inboundIds []int, code string) (*model.ShopOrder, error) {
	return s.createOrder(tgUserID, plan, inboundIds, code, "")
}

// createOrder places an order; a non-empty renewOf marks it as a renewal of that
// delivered client, which delivery extends instead of creating a second client.
func (s *ShopService) createOrder(tgUserID int64, plan ShopPlan, inboundIds []int, code, renewOf string) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()
	if blocked, err := s.IsBuyerBlocked(tgUserID); err != nil {
		return nil, err
	} else if blocked {
		return nil, ErrShopBuyerBlocked
	}
	var open int64
	err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status IN ?", tgUserID,
			[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Count(&open).Error
	if err != nil {
		return nil, err
	}
	if open > 0 {
		return nil, ErrShopOrderPending
	}
	// Only a top-up still awaiting its photo competes for the buyer's receipt;
	// one already pending has its photo and does not block an order.
	var openTopups int64
	if err := db.Model(&model.ShopTopup{}).
		Where("tg_user_id = ? AND status = ?", tgUserID, model.ShopOrderAwaitingReceipt).
		Count(&openTopups).Error; err != nil {
		return nil, err
	}
	if openTopups > 0 {
		return nil, ErrShopTopupOpen
	}
	if err := s.checkStock(plan); err != nil {
		return nil, err
	}
	// The window is checked at the moment of the order, not when the keyboard
	// was drawn, so a checkout that sat past the deadline cannot still buy.
	if !plan.OnSale(time.Now().UnixMilli()) {
		return nil, ErrShopPlanOffSale
	}
	if err := s.checkBuyerLimit(tgUserID, plan); err != nil {
		return nil, err
	}
	quote, err := s.QuoteDiscount(tgUserID, plan, code)
	if err != nil {
		return nil, err
	}
	inboundIds = normalizeInboundIDs(inboundIds)
	firstInbound := 0
	if len(inboundIds) > 0 {
		firstInbound = inboundIds[0]
	}
	inboundIdsJSON, _ := json.Marshal(inboundIds)
	order := &model.ShopOrder{
		TgUserID:       tgUserID,
		PlanId:         plan.Id,
		PlanTitle:      plan.Title(),
		TrafficGB:      plan.TrafficGB,
		Days:           plan.Days,
		Price:          quote.Final,
		OriginalPrice:  plan.Price,
		DiscountCode:   quote.Code,
		DiscountAmount: quote.Amount,
		InboundId:      firstInbound,
		InboundIds:     string(inboundIdsJSON),
		Status:         model.ShopOrderAwaitingReceipt,
		RenewOf:        renewOf,
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(order).Error; err != nil {
			return err
		}
		return claimDiscountTx(tx, quote.Code)
	}); err != nil {
		return nil, err
	}
	return order, nil
}

// checkStock refuses an order no copy is left for, counting the approved and
// the open orders so a limited plan cannot oversell.
func (s *ShopService) checkStock(plan ShopPlan) error {
	if !plan.Limited() {
		return nil
	}
	counts, err := s.PlanCounts()
	if err != nil {
		return err
	}
	if counts.RemainingOf(plan) <= 0 {
		return ErrShopOutOfStock
	}
	return nil
}

// checkBuyerLimit refuses an order past the plan's per-buyer cap. A rejected
// order does not count, so a buyer whose payment failed or who cancelled can try
// again; a renewal counts, because it is another sale of the same package.
func (s *ShopService) checkBuyerLimit(tgUserID int64, plan ShopPlan) error {
	if plan.PerBuyer <= 0 {
		return nil
	}
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	var count int64
	err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND plan_id = ? AND status NOT IN ?",
			tgUserID, plan.Id, []string{model.ShopOrderRejected, model.ShopOrderCanceled}).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count >= int64(plan.PerBuyer) {
		return ErrShopPerBuyerLimit
	}
	return nil
}

// OpenOrder returns the buyer's order that still waits on them or an admin:
// awaiting a receipt, or pending approval. A buyer has at most one at a time.
func (s *ShopService) OpenOrder(tgUserID int64) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	order := model.ShopOrder{}
	err := db.
		Where("tg_user_id = ? AND status IN ?", tgUserID,
			[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Order("id DESC").First(&order).Error
	if err != nil {
		return nil, err
	}
	return &order, nil
}

// AttachReceipt stores the buyer's payment photo and moves the order into the
// admin's pending queue in one statement, so a retried upload cannot double it.
func (s *ShopService) AttachReceipt(id int, fileID string) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	res := db.Model(&model.ShopOrder{}).
		Where("id = ? AND status = ?", id, model.ShopOrderAwaitingReceipt).
		Updates(map[string]any{
			"status":          model.ShopOrderPending,
			"receipt_file_id": fileID,
			"updated_at":      time.Now().UnixMilli(),
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		return nil, ErrShopOrderNotPending
	}
	return s.GetOrder(id)
}

// CancelAwaitingOrder withdraws an order the buyer never paid for. It only
// touches an awaiting_receipt row, so an order already in the admin queue stays,
// and it returns the coupon use the order was holding.
func (s *ShopService) CancelAwaitingOrder(id int) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	canceled := false
	err := db.Transaction(func(tx *gorm.DB) error {
		order := model.ShopOrder{}
		if err := tx.First(&order, "id = ?", id).Error; err != nil {
			return err
		}
		if order.Status != model.ShopOrderAwaitingReceipt {
			return nil
		}
		res := tx.Model(&model.ShopOrder{}).
			Where("id = ? AND status = ?", id, model.ShopOrderAwaitingReceipt).
			Updates(map[string]any{
				"status":     model.ShopOrderCanceled,
				"updated_at": time.Now().UnixMilli(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return nil
		}
		canceled = true
		return releaseDiscountTx(tx, order.DiscountCode)
	})
	return canceled, err
}

// CancelOrderForBuyer drops one of the buyer's own unpaid orders, so a changed
// mind does not need an admin. Any other order is refused as not found rather
// than as forbidden, so a stale button cannot probe someone else's rows.
func (s *ShopService) CancelOrderForBuyer(tgUserID int64, id int) (bool, error) {
	order, err := s.GetOrder(id)
	if err != nil {
		return false, err
	}
	if order.TgUserID != tgUserID {
		return false, ErrShopOrderNotFound
	}
	if order.Status != model.ShopOrderAwaitingReceipt {
		return false, nil
	}
	return s.CancelAwaitingOrder(id)
}

// ExpireUnpaidOrders cancels the checkouts that waited past the configured
// timeout for a receipt. They return so the caller can tell each buyer, and a
// disabled timeout cancels nothing.
func (s *ShopService) ExpireUnpaidOrders(now time.Time) ([]model.ShopOrder, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if cfg.UnpaidHours <= 0 {
		return nil, nil
	}
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	cutoff := now.Add(-time.Duration(cfg.UnpaidHours) * time.Hour).UnixMilli()
	stale := make([]model.ShopOrder, 0)
	if err := db.Where("status = ? AND created_at < ?", model.ShopOrderAwaitingReceipt, cutoff).
		Order("id ASC").Find(&stale).Error; err != nil {
		return nil, err
	}
	canceled := make([]model.ShopOrder, 0, len(stale))
	for _, order := range stale {
		ok, err := s.CancelAwaitingOrder(order.Id)
		if err != nil {
			return canceled, err
		}
		if ok {
			canceled = append(canceled, order)
		}
	}
	return canceled, nil
}

// NudgeUnpaidOrders claims the checkouts that have waited past the configured
// reminder window without a receipt. The claim is a conditional update, so a
// second panel process or a second tick cannot remind the same order twice, and
// the claimed rows are returned for the caller to send.
func (s *ShopService) NudgeUnpaidOrders(now time.Time) ([]model.ShopOrder, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if cfg.ReceiptNudgeMinutes <= 0 {
		return nil, nil
	}
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	cutoff := now.Add(-time.Duration(cfg.ReceiptNudgeMinutes) * time.Minute).UnixMilli()
	stalled := make([]model.ShopOrder, 0)
	if err := db.Where("status = ? AND nudged_at = 0 AND created_at < ?",
		model.ShopOrderAwaitingReceipt, cutoff).
		Order("id ASC").Find(&stalled).Error; err != nil {
		return nil, err
	}
	claimed := make([]model.ShopOrder, 0, len(stalled))
	for _, order := range stalled {
		res := db.Model(&model.ShopOrder{}).
			Where("id = ? AND status = ? AND nudged_at = 0", order.Id, model.ShopOrderAwaitingReceipt).
			Update("nudged_at", now.UnixMilli())
		if res.Error != nil {
			return claimed, res.Error
		}
		if res.RowsAffected == 1 {
			claimed = append(claimed, order)
		}
	}
	return claimed, nil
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
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	orders := make([]model.ShopOrder, 0)
	err := db.Where("tg_user_id = ?", tgUserID).Order("id DESC").Limit(limit).Find(&orders).Error
	return orders, err
}

// ClaimOrder moves a pending order to approved in one statement, so two admins
// tapping approve cannot create the client twice. The panel and the bot both go
// through it, and it is the note-free entry for every caller that has no note.
func (s *ShopService) ClaimOrder(id int, email string) (bool, error) {
	return s.claimOrder(id, email, "")
}

// claimOrder also stores the admin's note in the same update that claims the
// order, so the delivery message cannot miss it and a failed delivery clears it
// with the rest of the claim.
func (s *ShopService) claimOrder(id int, email, note string) (bool, error) {
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	note = strings.TrimSpace(note)
	updates := map[string]any{
		"status":     model.ShopOrderApproved,
		"email":      email,
		"updated_at": time.Now().UnixMilli(),
	}
	if note != "" {
		updates["deliver_note"] = note
	}
	res := db.Model(&model.ShopOrder{}).
		Where("id = ? AND status = ?", id, model.ShopOrderPending).
		Updates(updates)
	return res.RowsAffected == 1, res.Error
}

// ApproveOrder claims a pending order and creates its client, so the panel and
// the bot deliver through one path.
func (s *ShopService) ApproveOrder(id int) (*model.ShopOrder, error) {
	return s.ApproveOrderWithNote(id, "")
}

// ApproveOrderWithNote delivers an order with the admin's note on it. The note
// is bounded here rather than only in the panel, because the bot's approval
// picker and any future caller reach the same service.
func (s *ShopService) ApproveOrderWithNote(id int, note string) (*model.ShopOrder, error) {
	note = strings.TrimSpace(note)
	if len([]rune(note)) > shopMaxDeliverNoteLen {
		return nil, ErrShopDeliverNote
	}
	order, err := s.GetOrder(id)
	if err != nil {
		return nil, err
	}
	if order.Status != model.ShopOrderPending {
		return nil, ErrShopOrderNotPending
	}
	validIDs, err := s.orderInbounds(order)
	if err != nil {
		return nil, err
	}
	email := order.RenewOf
	if email == "" {
		email = s.newOrderEmail(order.TgUserID)
	}
	claimed, err := s.claimOrder(id, email, note)
	if err != nil {
		return nil, err
	}
	if !claimed {
		return nil, ErrShopOrderNotPending
	}
	needRestart, err := s.deliverShopClient(order, validIDs, email)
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
	order.DeliverNote = note
	// A delivered order earns its cashback once; a payment problem must not undo
	// a client Telegram already told the buyer about.
	if cfg, cfgErr := s.GetConfig(); cfgErr == nil && cfg.CashbackPercent > 0 && order.Price > 0 {
		amount := order.Price * int64(cfg.CashbackPercent) / 100
		if amount > 0 {
			if err := s.CreditWallet(order.TgUserID, amount, model.ShopWalletCashback, order.Id); err != nil {
				logger.Warning("shop: cannot credit cashback for order", order.Id, ":", err)
			}
		}
	}
	// The inviter is paid on the invited buyer's first delivered order. This is
	// logged rather than returned, because the config is already delivered.
	s.CreditReferralReward(order)
	return order, nil
}

// resolveShopInbounds keeps the inbounds that really exist, falling back to the
// shop's current selection when an order carries none. It refuses delivery when
// nothing is left to deliver into.
func (s *ShopService) resolveShopInbounds(ids []int) ([]int, error) {
	ids = normalizeInboundIDs(ids)
	if len(ids) == 0 {
		if cfg, err := s.GetConfig(); err == nil {
			ids = append([]int{}, cfg.InboundIds...)
		}
	}
	inboundService := InboundService{}
	valid := make([]int, 0, len(ids))
	for _, id := range ids {
		inbound, err := inboundService.GetInbound(id)
		if err == nil && inbound != nil {
			valid = append(valid, inbound.Id)
		}
	}
	if len(valid) == 0 {
		return nil, ErrShopNoInbound
	}
	return valid, nil
}

// orderInbounds resolves the inbounds an order sells in.
func (s *ShopService) orderInbounds(order *model.ShopOrder) ([]int, error) {
	return s.resolveShopInbounds(orderInboundIDs(order))
}

// createShopClient creates the client an order bought, so an approved order and
// a free trial deliver through the same code.
func (s *ShopService) createShopClient(order *model.ShopOrder, inboundIDs []int, email string) (bool, error) {
	inboundService := InboundService{}
	clientService := ClientService{}
	return clientService.Create(&inboundService, &ClientCreatePayload{
		Client: model.Client{
			Email:      email,
			Enable:     true,
			TotalGB:    order.TrafficGB * 1024 * 1024 * 1024,
			ExpiryTime: time.Now().AddDate(0, 0, order.Days).UnixMilli(),
			TgID:       order.TgUserID,
			SubID:      shopRandomToken(16),
			Comment:    "shop order #" + strconv.Itoa(order.Id),
		},
		InboundIds: inboundIDs,
	})
}

// TrialPlan is the free package the shop offers, if the admin configured one.
func (s *ShopService) TrialPlan(cfg *ShopConfig) (ShopPlan, bool) {
	if cfg == nil || !cfg.TrialEnable || cfg.TrialTrafficGB <= 0 || cfg.TrialDays <= 0 {
		return ShopPlan{}, false
	}
	return ShopPlan{Id: ShopTrialPlanID, TrafficGB: cfg.TrialTrafficGB, Days: cfg.TrialDays}, true
}

// CreateTrialOrder grants the free package and delivers it at once: a trial an
// admin had to approve would only be a slower, unpaid order. A buyer takes the
// trial once, and one still holding an open order waits for that one first.
func (s *ShopService) CreateTrialOrder(tgUserID int64) (*model.ShopOrder, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	cfg, err := s.GetConfig()
	if err != nil {
		return nil, err
	}
	if !cfg.Enable {
		return nil, ErrShopClosed
	}
	plan, ok := s.TrialPlan(cfg)
	if !ok {
		return nil, ErrShopTrialOff
	}
	if blocked, err := s.IsBuyerBlocked(tgUserID); err != nil {
		return nil, err
	} else if blocked {
		return nil, ErrShopBuyerBlocked
	}

	shopOrderMu.Lock()
	defer shopOrderMu.Unlock()
	// Only an order that still stands counts as taking the trial: a failed
	// delivery leaves a rejected row, and the buyer may try again.
	var used int64
	if err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND plan_id = ? AND status NOT IN ?",
			tgUserID, ShopTrialPlanID, []string{model.ShopOrderRejected, model.ShopOrderCanceled}).
		Count(&used).Error; err != nil {
		return nil, err
	}
	if used > 0 {
		return nil, ErrShopTrialUsed
	}
	var open int64
	if err := db.Model(&model.ShopOrder{}).
		Where("tg_user_id = ? AND status IN ?", tgUserID,
			[]string{model.ShopOrderAwaitingReceipt, model.ShopOrderPending}).
		Count(&open).Error; err != nil {
		return nil, err
	}
	if open > 0 {
		return nil, ErrShopOrderPending
	}
	validIDs, err := s.resolveShopInbounds(nil)
	if err != nil {
		return nil, err
	}
	inboundJSON, _ := json.Marshal(validIDs)
	order := &model.ShopOrder{
		TgUserID:   tgUserID,
		PlanId:     ShopTrialPlanID,
		PlanTitle:  plan.Title(),
		TrafficGB:  plan.TrafficGB,
		Days:       plan.Days,
		InboundId:  validIDs[0],
		InboundIds: string(inboundJSON),
		Status:     model.ShopOrderPending,
	}
	if err := db.Create(order).Error; err != nil {
		return nil, err
	}
	email := s.newOrderEmail(tgUserID)
	claimed, err := s.ClaimOrder(order.Id, email)
	if err != nil || !claimed {
		s.markTrialFailed(order.Id)
		if err != nil {
			return nil, err
		}
		return nil, ErrShopOrderNotPending
	}
	needRestart, err := s.createShopClient(order, validIDs, email)
	if needRestart {
		xrayService := XrayService{}
		xrayService.SetToNeedRestart()
	}
	if err != nil {
		s.markTrialFailed(order.Id)
		return nil, err
	}
	order.Email = email
	order.Status = model.ShopOrderApproved
	return order, nil
}

// markTrialFailed rejects a trial that could not be delivered, so it neither
// uses up the buyer's one trial nor keeps the shop blocked for them.
func (s *ShopService) markTrialFailed(id int) {
	db := database.GetDB()
	if db == nil {
		return
	}
	if err := db.Model(&model.ShopOrder{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"status":     model.ShopOrderRejected,
			"updated_at": time.Now().UnixMilli(),
		}).Error; err != nil {
		logger.Warning("shop: cannot reject an undelivered trial order", id, ":", err)
	}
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
	category = strings.TrimSpace(category)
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
			"status":       model.ShopOrderPending,
			"email":        "",
			"deliver_note": "",
			"updated_at":   time.Now().UnixMilli(),
		}).Error
}

// RejectOrder cancels a pending order; it refuses one already handled. An order
// the buyer paid for from their balance is refunded in the same transaction, so
// a rejection never keeps the money.
// RejectOrder refuses a waiting order and refunds a wallet payment. The reason
// is optional and travels to the buyer, so a refusal can explain itself.
func (s *ShopService) RejectOrder(id int, reason string) (bool, error) {
	reason = strings.TrimSpace(reason)
	if len([]rune(reason)) > shopMaxRejectReasonLen {
		return false, ErrShopRejectReason
	}
	db := database.GetDB()
	if db == nil {
		return false, errors.New("database is not ready")
	}
	rejected := false
	err := db.Transaction(func(tx *gorm.DB) error {
		order := model.ShopOrder{}
		if err := tx.First(&order, "id = ?", id).Error; err != nil {
			return err
		}
		if order.Status != model.ShopOrderPending {
			return nil
		}
		res := tx.Model(&model.ShopOrder{}).
			Where("id = ? AND status = ?", id, model.ShopOrderPending).
			Updates(map[string]any{
				"status":        model.ShopOrderRejected,
				"reject_reason": reason,
				"updated_at":    time.Now().UnixMilli(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return nil
		}
		rejected = true
		// The coupon use is returned whether the buyer paid from the balance or
		// not: a refused order never spent it.
		if err := releaseDiscountTx(tx, order.DiscountCode); err != nil {
			return err
		}
		if !order.PaidFromWallet || order.Price <= 0 {
			return nil
		}
		return creditWalletTx(tx, order.TgUserID, order.Price, model.ShopWalletRefund, order.Id)
	})
	return rejected, err
}

// orderInboundIDs decodes the inbounds an order reserved when it was placed.
func orderInboundIDs(order *model.ShopOrder) []int {
	ids := []int{}
	if strings.TrimSpace(order.InboundIds) != "" {
		_ = json.Unmarshal([]byte(order.InboundIds), &ids)
	}
	if len(ids) == 0 && order.InboundId > 0 {
		ids = []int{order.InboundId}
	}
	return normalizeInboundIDs(ids)
}

// loadPlans reads the plans column without touching the settings.
func (s *ShopService) loadPlans() ([]ShopPlan, error) {
	db := database.GetDB()
	if db == nil {
		return []ShopPlan{}, nil
	}
	row := model.ShopConfig{}
	if err := db.Select("plans").First(&row, "id = ?", shopConfigRowID).Error; err != nil {
		if database.IsNotFound(err) {
			return []ShopPlan{}, nil
		}
		return nil, err
	}
	return decodeShopPlans(row.Plans), nil
}

// savePlans writes the plans column without touching the settings.
func (s *ShopService) savePlans(plans []ShopPlan) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	if plans == nil {
		plans = []ShopPlan{}
	}
	plansJSON, err := json.Marshal(plans)
	if err != nil {
		return err
	}
	if err := ensureShopConfigRow(db); err != nil {
		return err
	}
	return db.Model(&model.ShopConfig{}).
		Where("id = ?", shopConfigRowID).
		Update("plans", string(plansJSON)).Error
}

// ensureShopConfigRow creates the single settings row on a fresh panel.
func ensureShopConfigRow(db *gorm.DB) error {
	if db == nil {
		return errors.New("database is not ready")
	}
	row := model.ShopConfig{Id: shopConfigRowID}
	return db.Where("id = ?", shopConfigRowID).FirstOrCreate(&row).Error
}

// decodeShopInboundIDs reads the JSON list, falling back to the legacy single
// inbound_id so an old row keeps selling through the same inbound.
func decodeShopInboundIDs(row model.ShopConfig) []int {
	ids := []int{}
	if strings.TrimSpace(row.InboundIds) != "" {
		_ = json.Unmarshal([]byte(row.InboundIds), &ids)
	}
	if len(ids) == 0 && row.InboundId > 0 {
		ids = []int{row.InboundId}
	}
	return normalizeInboundIDs(ids)
}

func normalizeInboundIDs(ids []int) []int {
	out := make([]int, 0, len(ids))
	seen := map[int]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// normalizeShopChannelID accepts the forms an admin copies from Telegram: a
// full t.me link, an @username, a bare username or a numeric chat id. It reports
// false for anything else, so a typo is refused instead of stored.
func normalizeShopChannelID(raw string) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", true
	}
	if strings.HasPrefix(value, "https://") {
		value = strings.TrimPrefix(value, "https://")
	} else if strings.HasPrefix(value, "http://") {
		value = strings.TrimPrefix(value, "http://")
	}
	if i := strings.Index(value, "t.me/"); i >= 0 {
		value = value[i+len("t.me/"):]
	}
	if i := strings.IndexAny(value, "?#"); i >= 0 {
		value = value[:i]
	}
	value = strings.TrimSuffix(value, "/")
	value = strings.TrimPrefix(value, "@")
	if value == "" {
		return "", false
	}
	if value[0] == '-' || (value[0] >= '0' && value[0] <= '9') {
		for _, r := range value {
			if r != '-' && (r < '0' || r > '9') {
				return "", false
			}
		}
		return value, true
	}
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' {
			return "", false
		}
	}
	return "@" + value, true
}

// decodeShopPlans reads the JSON plan list and repairs ids a legacy row may
// miss, so every plan can be edited and ordered by a stable id.
func decodeShopPlans(raw string) []ShopPlan {
	plans := []ShopPlan{}
	if strings.TrimSpace(raw) == "" {
		return plans
	}
	if err := json.Unmarshal([]byte(raw), &plans); err != nil {
		return []ShopPlan{}
	}
	seen := map[string]bool{}
	for i := range plans {
		plans[i].Category = strings.TrimSpace(plans[i].Category)
		plans[i].Id = strings.TrimSpace(plans[i].Id)
		if plans[i].Id == "" || seen[plans[i].Id] {
			plans[i].Id = uniquePlanID(plans, plans[i])
		}
		seen[plans[i].Id] = true
	}
	return plans
}

// normalizeShopPlan trims the category and rejects an impossible package.
func normalizeShopPlan(plan ShopPlan) (ShopPlan, error) {
	plan.Id = strings.TrimSpace(plan.Id)
	plan.Category = strings.TrimSpace(plan.Category)
	if len(plan.Category) > shopMaxCategoryLen {
		return ShopPlan{}, ErrShopPlanCategory
	}
	if plan.TrafficGB < 1 || plan.TrafficGB > shopMaxTrafficGB {
		return ShopPlan{}, ErrShopPlanTraffic
	}
	if plan.Days < 1 || plan.Days > shopMaxDays {
		return ShopPlan{}, ErrShopPlanDays
	}
	if plan.Price < 0 {
		return ShopPlan{}, ErrShopPlanPrice
	}
	if plan.Stock < 0 || plan.Stock > shopMaxStock {
		return ShopPlan{}, ErrShopPlanStock
	}
	// PerBuyer caps how many copies one buyer may hold; 0 is unlimited.
	if plan.PerBuyer < 0 || plan.PerBuyer > shopMaxPerBuyer {
		return ShopPlan{}, ErrShopPlanPerBuyer
	}
	// A sell window is either side of "now" or open; both boundaries are optional
	// but a closed window that ends before it starts sells nothing forever.
	if plan.SellFrom < 0 || plan.SellUntil < 0 {
		return ShopPlan{}, ErrShopPlanWindow
	}
	if plan.SellFrom > 0 && plan.SellUntil > 0 && plan.SellUntil <= plan.SellFrom {
		return ShopPlan{}, ErrShopPlanWindow
	}
	// The note is a selling line, not a description page: one trimmed sentence
	// under the price.
	plan.Note = strings.TrimSpace(plan.Note)
	if len([]rune(plan.Note)) > shopMaxPlanNoteLen {
		return ShopPlan{}, ErrShopPlanNote
	}
	return plan, nil
}

// checkPlanClash refuses two plans that render the same button.
func checkPlanClash(plans []ShopPlan, candidate ShopPlan, skip int) error {
	for i, plan := range plans {
		if i == skip {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(plan.Category), candidate.Category) &&
			plan.TrafficGB == candidate.TrafficGB &&
			plan.Days == candidate.Days {
			return ErrShopPlanDuplicate
		}
	}
	return nil
}

// uniquePlanID builds a readable, url-safe id that no other plan already uses.
func uniquePlanID(plans []ShopPlan, plan ShopPlan) string {
	base := planSlug(plan.Category)
	stem := fmt.Sprintf("%dgb-%dd", plan.TrafficGB, plan.Days)
	candidate := stem
	if base != "" {
		candidate = base + "-" + stem
	}
	used := map[string]bool{}
	for _, other := range plans {
		used[other.Id] = true
	}
	if !used[candidate] {
		return candidate
	}
	for n := 2; ; n++ {
		next := fmt.Sprintf("%s-%d", candidate, n)
		if !used[next] {
			return next
		}
	}
}

// planSlug turns a category into the same ascii stem the bot uses in ids.
func planSlug(category string) string {
	var out strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(category)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			out.WriteRune(r)
			lastDash = false
		case !lastDash && out.Len() > 0:
			out.WriteByte('-')
			lastDash = true
		}
	}
	slug := strings.Trim(out.String(), "-")
	if len(slug) > 32 {
		slug = strings.Trim(slug[:32], "-")
	}
	return slug
}
