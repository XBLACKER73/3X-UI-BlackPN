package model

// ShopConfig is the single settings row (Id 1) of the Telegram bot shop.
type ShopConfig struct {
	Id         int    `json:"id" gorm:"primaryKey"`
	Enable     bool   `json:"enable" gorm:"default:false"`
	CardNumber string `json:"cardNumber" gorm:"column:card_number"`
	CardHolder string `json:"cardHolder" gorm:"column:card_holder"`
	InboundId  int    `json:"inboundId" gorm:"column:inbound_id;default:0"`
	// InboundIds stores the sale inbounds as JSON; multi-select replaces the
	// single inboundId above, which stays for older rows.
	InboundIds string `json:"inboundIds" gorm:"column:inbound_ids;type:text"`
	// Plans holds the priced packages as JSON; they are small and edited as a whole.
	Plans     string `json:"plans" gorm:"type:text"`
	UpdatedAt int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`

	// WalletEnable opens the buyer wallet: prepaid balance, top-up requests and
	// paying an order from the balance instead of a receipt.
	WalletEnable bool `json:"walletEnable" gorm:"column:wallet_enable;default:false"`
	// MinTopup is the smallest wallet top-up accepted, in the shop currency.
	MinTopup int64 `json:"minTopup" gorm:"column:min_topup;default:0"`
	// CashbackPercent credits this share of an approved order back to the
	// buyer's wallet; 0 turns cashback off.
	CashbackPercent int `json:"cashbackPercent" gorm:"column:cashback_percent;default:0"`
	// WalletAutoDeliver delivers an order the buyer already paid from the
	// balance straight away; the admin keeps only the report, not a queue item.
	WalletAutoDeliver bool `json:"walletAutoDeliver" gorm:"column:wallet_auto_deliver;default:false"`
	// LowStockThreshold alerts the admins when an approved order leaves this
	// many copies of a limited plan; 0 turns the alert off.
	LowStockThreshold int `json:"lowStockThreshold" gorm:"column:low_stock_threshold;default:0"`
	// BlockedBuyers holds the Telegram ids the shop refuses, as a JSON array.
	BlockedBuyers string `json:"blockedBuyers" gorm:"column:blocked_buyers;type:text"`
	// RenewEnable offers the renewal button on a delivered order, so a buyer can
	// buy the same plan again without the admin creating a second client.
	RenewEnable bool `json:"renewEnable" gorm:"column:renew_enable;default:true"`
	// RenewMode says what a renewal does with the traffic: add keeps what is
	// left and adds the plan on top, reset starts the plan's amount again.
	RenewMode string `json:"renewMode" gorm:"column:renew_mode;default:add"`
	// TrialEnable offers one free package to a buyer who never bought anything.
	// TrialTrafficGB and TrialDays size it; the trial is offered only when both
	// are set, so enabling the switch before filling them changes nothing.
	TrialEnable    bool  `json:"trialEnable" gorm:"column:trial_enable;default:false"`
	TrialTrafficGB int64 `json:"trialTrafficGb" gorm:"column:trial_traffic_gb;default:0"`
	TrialDays      int   `json:"trialDays" gorm:"column:trial_days;default:0"`
	// ReferralEnable rewards the buyer who invited a new customer. The reward is
	// paid once, when the invited buyer's first order is approved.
	ReferralEnable bool `json:"referralEnable" gorm:"column:referral_enable;default:false"`
	// ReferralMode picks how the reward is measured: ShopReferralPercent of the
	// order price, or ShopReferralFixed units of the shop currency.
	ReferralMode string `json:"referralMode" gorm:"column:referral_mode;default:percent"`
	// ReferralPercent is the share credited for a percent reward.
	ReferralPercent int `json:"referralPercent" gorm:"column:referral_percent;default:0"`
	// ReferralFixed is the amount credited for a fixed reward.
	ReferralFixed int64 `json:"referralFixed" gorm:"column:referral_fixed;default:0"`
	// ReferralNewUserCredit gives the invited buyer a welcome balance with their
	// first delivered order; 0 leaves them without a bonus.
	ReferralNewUserCredit int64 `json:"referralNewUserCredit" gorm:"column:referral_new_user_credit;default:0"`
	// ReminderEnable sends the automatic warnings; the thresholds decide when.
	ReminderEnable         bool `json:"reminderEnable" gorm:"column:reminder_enable;default:false"`
	ReminderTrafficPercent int  `json:"reminderTrafficPercent" gorm:"column:reminder_traffic_percent;default:0"`
	ReminderExpiryDays     int  `json:"reminderExpiryDays" gorm:"column:reminder_expiry_days;default:0"`
	// Loyalty rewards the buyers who keep coming back: once they hold this many
	// approved orders, every further purchase is automatically cheaper.
	LoyaltyEnable  bool `json:"loyaltyEnable" gorm:"column:loyalty_enable;default:false"`
	LoyaltyOrders  int  `json:"loyaltyOrders" gorm:"column:loyalty_orders;default:0"`
	LoyaltyPercent int  `json:"loyaltyPercent" gorm:"column:loyalty_percent;default:0"`
	// TopupBonusPercent adds a share to an approved deposit, from TopupBonusMin up
	// to a TopupBonusMax bonus; 0 percent turns it off.
	TopupBonusPercent int   `json:"topupBonusPercent" gorm:"column:topup_bonus_percent;default:0"`
	TopupBonusMin     int64 `json:"topupBonusMin" gorm:"column:topup_bonus_min;default:0"`
	TopupBonusMax     int64 `json:"topupBonusMax" gorm:"column:topup_bonus_max;default:0"`
	// UnpaidHours cancels an order that waited this long for its receipt, so an
	// abandoned checkout cannot block the next purchase; 0 never expires.
	UnpaidHours int `json:"unpaidHours" gorm:"column:unpaid_hours;default:0"`
	// ReceiptNudgeMinutes reminds a buyer who has not sent the receipt yet; 0
	// turns the reminder off.
	ReceiptNudgeMinutes int `json:"receiptNudgeMinutes" gorm:"column:receipt_nudge_minutes;default:0"`
	// The channel gate asks a buyer to join a channel before ordering.
	ChannelGateEnable bool   `json:"channelGateEnable" gorm:"column:channel_gate_enable;default:false"`
	ChannelGateID     string `json:"channelGateId" gorm:"column:channel_gate_id;type:text"`
	ChannelGateLink   string `json:"channelGateLink" gorm:"column:channel_gate_link;type:text"`
	// The storewide sale takes a share off every plan for a window. A zero
	// boundary means open-ended, so the admin sets only the side they need.
	SaleEnable   bool  `json:"saleEnable" gorm:"column:sale_enable;default:false"`
	SalePercent  int   `json:"salePercent" gorm:"column:sale_percent;default:0"`
	SaleStartsAt int64 `json:"saleStartsAt" gorm:"column:sale_starts_at;default:0"`
	SaleEndsAt   int64 `json:"saleEndsAt" gorm:"column:sale_ends_at;default:0"`
	// ReportEnable sends the admins one summary a day at ReportHour; ReportLastAt
	// remembers the last send so a restart or a second process cannot repeat it.
	ReportEnable bool  `json:"reportEnable" gorm:"column:report_enable;default:false"`
	ReportHour   int   `json:"reportHour" gorm:"column:report_hour;default:9"`
	ReportLastAt int64 `json:"reportLastAt" gorm:"column:report_last_at;default:0"`
	// PaymentNote rides along with the card on the payment screens, for the
	// exact-amount rule or a bank's working hours.
	PaymentNote string `json:"paymentNote" gorm:"column:payment_note;type:text"`
	// SupportLink puts a help button on the shop screens; empty hides it.
	SupportLink string `json:"supportLink" gorm:"column:support_link;type:text"`
	// TopupPresets holds the quick wallet amounts as a JSON array, so a buyer can
	// tap a rounded sum instead of typing it.
	TopupPresets string `json:"topupPresets" gorm:"column:topup_presets;type:text"`
	// RejectReasons holds the admin's canned notes for a refused order as a JSON
	// array, so the bot can offer them as buttons and the panel as suggestions.
	RejectReasons string `json:"rejectReasons" gorm:"column:reject_reasons;type:text"`
	// DeliverNotes holds the admin's canned notes for a delivered order as a JSON
	// array: a welcome line, a usage rule, the support handle.
	DeliverNotes string `json:"deliverNotes" gorm:"column:deliver_notes;type:text"`
	// FeedbackEnable asks a buyer how the purchase went once the order is
	// delivered; FeedbackDelayHours is the wait before the question.
	FeedbackEnable     bool `json:"feedbackEnable" gorm:"column:feedback_enable;default:false"`
	FeedbackDelayHours int  `json:"feedbackDelayHours" gorm:"column:feedback_delay_hours;default:24"`
	// PaygEnable opens pay-as-you-go: the buyer chooses traffic and days, the
	// price comes from the three amounts below, and the order rides the normal path.
	PaygEnable      bool  `json:"paygEnable" gorm:"column:payg_enable;default:false"`
	PaygBasePrice   int64 `json:"paygBasePrice" gorm:"column:payg_base_price;default:0"`
	PaygPricePerGB  int64 `json:"paygPricePerGb" gorm:"column:payg_price_per_gb;default:0"`
	PaygPricePerDay int64 `json:"paygPricePerDay" gorm:"column:payg_price_per_day;default:0"`
	PaygRoundTo     int64 `json:"paygRoundTo" gorm:"column:payg_round_to;default:0"`
	PaygMinGB       int64 `json:"paygMinGb" gorm:"column:payg_min_gb;default:0"`
	PaygMaxGB       int64 `json:"paygMaxGb" gorm:"column:payg_max_gb;default:0"`
	PaygGBStep      int64 `json:"paygGbStep" gorm:"column:payg_gb_step;default:0"`
	PaygMinDays     int   `json:"paygMinDays" gorm:"column:payg_min_days;default:0"`
	PaygMaxDays     int   `json:"paygMaxDays" gorm:"column:payg_max_days;default:0"`
	PaygDayStep     int   `json:"paygDayStep" gorm:"column:payg_day_step;default:0"`
	PaygPerBuyer    int   `json:"paygPerBuyer" gorm:"column:payg_per_buyer;default:0"`
	// PaygPresets holds the buyer's quick packages as JSON: {gb, days} pairs.
	PaygPresets string `json:"paygPresets" gorm:"column:payg_presets;type:text"`
	// PaygNote is an optional line the buyer reads on the PAYG screen.
	PaygNote string `json:"paygNote" gorm:"column:payg_note;type:text"`
	// Branding: the store's display name and tagline shown in the bot.
	BrandName    string `json:"brandName" gorm:"column:brand_name;type:text"`
	BrandTagline string `json:"brandTagline" gorm:"column:brand_tagline;type:text"`
	// TermsEnable requires a buyer to accept TermsText before using the bot or
	// the shop. Editing the text invalidates old acceptances automatically.
	TermsEnable bool   `json:"termsEnable" gorm:"column:terms_enable;default:false"`
	TermsText   string `json:"termsText" gorm:"column:terms_text;type:text"`
	// AddExistingEnable controls the "Add Existing Account" button, and
	// AddExistingUsernameEnable controls whether a config username may be used.
	AddExistingEnable         bool `json:"addExistingEnable" gorm:"column:add_existing_enable;default:false"`
	AddExistingUsernameEnable bool `json:"addExistingUsernameEnable" gorm:"column:add_existing_username_enable;default:false"`
	// Channel advertising: an optional banner line and link button shown on the
	// bot's welcome screen.
	AdEnable     bool   `json:"adEnable" gorm:"column:ad_enable;default:false"`
	AdText       string `json:"adText" gorm:"column:ad_text;type:text"`
	AdButtonText string `json:"adButtonText" gorm:"column:ad_button_text;type:text"`
	AdButtonURL  string `json:"adButtonUrl" gorm:"column:ad_button_url;type:text"`
	// ExpiredCleanupEnable removes clients whose expiry passed more than
	// ExpiredCleanupDays days ago; ExpiredCleanupDays 0 means right after expiry.
	ExpiredCleanupEnable bool `json:"expiredCleanupEnable" gorm:"column:expired_cleanup_enable;default:false"`
	ExpiredCleanupDays   int  `json:"expiredCleanupDays" gorm:"column:expired_cleanup_days;default:0"`
}

func (ShopConfig) TableName() string { return "shop_configs" }

// Shop order statuses. A new order waits for the buyer's payment receipt before
// it becomes pending, and a pending order is the only one an admin can act on.
const (
	ShopOrderAwaitingReceipt = "awaiting_receipt"
	ShopOrderPending         = "pending"
	ShopOrderApproved        = "approved"
	ShopOrderRejected        = "rejected"
	// ShopOrderCanceled is an unpaid order the buyer dropped or the shop expired,
	// which is not a rejection: nobody decided against the buyer.
	ShopOrderCanceled = "canceled"

	// ShopFeedbackUp and ShopFeedbackDown are the two answers to a feedback
	// request; anything else is refused, so the stored value is always readable.
	ShopFeedbackUp   = "up"
	ShopFeedbackDown = "down"
)

// ShopOrder is one customer's purchase; an admin claims it before delivery.
type ShopOrder struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TgUserID  int64  `json:"tgUserId" gorm:"column:tg_user_id;index"`
	PlanId    string `json:"planId" gorm:"column:plan_id"`
	PlanTitle string `json:"planTitle" gorm:"column:plan_title"`
	TrafficGB int64  `json:"trafficGb" gorm:"column:traffic_gb"`
	Days      int    `json:"days"`
	Price     int64  `json:"price"`
	InboundId int    `json:"inboundId" gorm:"column:inbound_id"`
	// InboundIds stores the sale inbounds used for this order as JSON.
	InboundIds string `json:"inboundIds" gorm:"column:inbound_ids;type:text"`
	Status     string `json:"status" gorm:"index;default:pending"`
	// Email is the delivered client's email, empty until an admin approves.
	Email string `json:"email"`
	// RenewOf is the delivered client a renewal extends, empty for a first sale.
	// Delivery updates that client instead of creating a second one.
	RenewOf string `json:"renewOf" gorm:"column:renew_of;index"`
	// ReceiptFileID is the Telegram file id of the buyer's payment photo; it is
	// set when the order leaves awaiting_receipt for pending.
	ReceiptFileID string `json:"receiptFileId" gorm:"column:receipt_file_id"`
	// PaidFromWallet marks an order the buyer already paid from their balance, so
	// it needs no receipt and a rejection has to refund the wallet.
	PaidFromWallet bool `json:"paidFromWallet" gorm:"column:paid_from_wallet;default:false"`
	// OriginalPrice keeps the plan's price before any discount, so a rejected
	// order and the admin report can both name what was actually charged.
	OriginalPrice int64 `json:"originalPrice" gorm:"column:original_price;default:0"`
	// DiscountCode is the coupon this order redeemed, empty when none.
	DiscountCode   string `json:"discountCode" gorm:"column:discount_code;index"`
	DiscountAmount int64  `json:"discountAmount" gorm:"column:discount_amount;default:0"`
	// NudgedAt is when the buyer was reminded to send the receipt; 0 means the
	// reminder has not been sent, so one order earns at most one nudge.
	NudgedAt int64 `json:"nudgedAt" gorm:"column:nudged_at;default:0"`
	// RejectReason is the admin's note on a refused order, sent to the buyer so a
	// cancellation says why instead of leaving them guessing.
	RejectReason string `json:"rejectReason" gorm:"column:reject_reason;type:text"`
	// DeliverNote is the admin's note on a delivered order, riding with the links
	// so a welcome line or a usage rule arrives with the config itself.
	DeliverNote string `json:"deliverNote" gorm:"column:deliver_note;type:text"`
	// FeedbackAskedAt is when the buyer was asked how the purchase went; 0 means
	// not yet, so one order earns at most one request. FeedbackRating is the
	// buyer's one-word answer, empty until they tap.
	FeedbackAskedAt int64  `json:"feedbackAskedAt" gorm:"column:feedback_asked_at;default:0"`
	FeedbackRating  string `json:"feedbackRating" gorm:"column:feedback_rating;type:text"`
	CreatedAt       int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt       int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopOrder) TableName() string { return "shop_orders" }

// Discount kinds. A percent coupon takes a share of the plan price; an amount
// coupon takes a fixed sum of the shop currency.
const (
	ShopDiscountPercent = "percent"
	ShopDiscountAmount  = "amount"
)

// ShopDiscount is one coupon admins create and buyers redeem. Every limit that
// matters is optional: an empty Plans or Categories list means the coupon covers
// the whole store, and 0 uses or 0 ExpiresAt means no cap.
type ShopDiscount struct {
	Id    int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Code  string `json:"code" gorm:"uniqueIndex;column:code"`
	Kind  string `json:"kind" gorm:"default:percent"`
	Value int64  `json:"value"`
	// MaxUses caps the total redemptions; 0 means unlimited.
	MaxUses int `json:"maxUses" gorm:"column:max_uses;default:0"`
	// Used counts redemptions that still hold their order; it is released when
	// an order is cancelled or rejected, so an abandoned checkout costs nothing.
	Used int `json:"used" gorm:"default:0"`
	// PerUserMax caps how many times one buyer may use it; 0 is read as 1.
	PerUserMax int `json:"perUserMax" gorm:"column:per_user_max;default:1"`
	// MinPrice is the smallest plan price the coupon applies to.
	MinPrice int64 `json:"minPrice" gorm:"column:min_price;default:0"`
	// FirstOrder narrows the coupon to a buyer who has not bought anything yet,
	// which makes it work as a welcome offer.
	FirstOrder bool `json:"firstOrder" gorm:"column:first_order;default:false"`
	// ExpiresAt is a unix millisecond deadline; 0 never expires.
	ExpiresAt int64 `json:"expiresAt" gorm:"column:expires_at;default:0"`
	// Plans and Categories narrow the coupon to JSON string lists.
	Plans      string `json:"plans" gorm:"column:plans;type:text"`
	Categories string `json:"categories" gorm:"column:categories;type:text"`
	Enable     bool   `json:"enable" gorm:"default:true"`
	CreatedAt  int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt  int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopDiscount) TableName() string { return "shop_discounts" }

// ShopWallet is one buyer's prepaid balance. The row is created on first use and
// every change goes through a ledger entry in the same transaction, so the two
// can be reconciled.
type ShopWallet struct {
	TgUserID  int64 `json:"tgUserId" gorm:"primaryKey;column:tg_user_id;autoIncrement:false"`
	Balance   int64 `json:"balance" gorm:"not null;default:0"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopWallet) TableName() string { return "shop_wallets" }

// Wallet entry kinds. Every balance change names why it happened, so the buyer's
// history and the admin's audit read the same rows.
const (
	ShopWalletTopup         = "topup"
	ShopWalletOrder         = "order"
	ShopWalletRefund        = "refund"
	ShopWalletCashback      = "cashback"
	ShopWalletAdjust        = "adjust"
	ShopWalletReferral      = "referral"
	ShopWalletReferralBonus = "referral_bonus"
	ShopWalletTopupBonus    = "topup_bonus"
	// ShopWalletPayg is a usage-based PayG cycle charge deducted from the wallet.
	ShopWalletPayg = "payg"
)

// ShopWalletEntry is one line of the wallet ledger. Amount is signed: a credit
// is positive, a purchase or a correction negative.
type ShopWalletEntry struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TgUserID  int64  `json:"tgUserId" gorm:"column:tg_user_id;index"`
	Amount    int64  `json:"amount"`
	Kind      string `json:"kind" gorm:"index"`
	RefId     int    `json:"refId" gorm:"column:ref_id"`
	CreatedAt int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (ShopWalletEntry) TableName() string { return "shop_wallet_entries" }

// ShopTopup is one wallet charge request: the buyer says how much, sends a
// card-to-card receipt photo, and an admin credits the wallet once.
type ShopTopup struct {
	Id            int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TgUserID      int64  `json:"tgUserId" gorm:"column:tg_user_id;index"`
	Amount        int64  `json:"amount"`
	ReceiptFileID string `json:"receiptFileId" gorm:"column:receipt_file_id"`
	// Bonus is the extra credit the shop added with this deposit, stored so the
	// buyer's notice and the ledger name the same figure whatever the settings do
	// afterwards.
	Bonus     int64  `json:"bonus" gorm:"column:bonus;default:0"`
	Status    string `json:"status" gorm:"index;default:awaiting_receipt"`
	CreatedAt int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopTopup) TableName() string { return "shop_topups" }

// A top-up walks the same statuses as an order: it waits for the buyer's photo,
// then for an admin, and only an approved one moves money.
func (t *ShopTopup) AwaitingReceipt() bool { return t.Status == ShopOrderAwaitingReceipt }

// ShopReferral binds a new buyer to the buyer who invited them. The unique index
// on NewUserID makes a link claimable once: a second tap from the same account
// cannot move the credit to another inviter.
type ShopReferral struct {
	Id         int   `json:"id" gorm:"primaryKey;autoIncrement"`
	NewUserID  int64 `json:"newUserId" gorm:"column:new_user_id;uniqueIndex"`
	ReferrerID int64 `json:"referrerId" gorm:"column:referrer_id;index"`
	// Credited marks the reward as paid. A rejected first order leaves the row
	// unpaid, so the buyer who invited them still earns it on a later purchase.
	Credited bool `json:"credited" gorm:"column:credited;default:false"`
	// OrderId is the approved order that paid the reward, for the ledger trail.
	OrderId   int   `json:"orderId" gorm:"column:order_id;default:0"`
	CreatedAt int64 `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt int64 `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopReferral) TableName() string { return "shop_referrals" }

// ShopReminder records one automatic notice already sent for a config, keyed by
// the limits it was about. A renewal changes the total or the expiry, so the
// signature changes and the buyer can be reminded again for the new period.
type ShopReminder struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	Email     string `json:"email" gorm:"column:email;index:idx_shop_reminder_once,unique,priority:1"`
	Kind      string `json:"kind" gorm:"column:kind;index:idx_shop_reminder_once,unique,priority:2"`
	Signature string `json:"signature" gorm:"column:signature;index:idx_shop_reminder_once,unique,priority:3"`
	SentAt    int64  `json:"sentAt" gorm:"column:sent_at;autoCreateTime:milli"`
}

func (ShopReminder) TableName() string { return "shop_reminders" }
