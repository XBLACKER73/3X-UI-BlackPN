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
}

func (ShopConfig) TableName() string { return "shop_configs" }

// Shop order statuses. A new order waits for the buyer's payment receipt before
// it becomes pending, and a pending order is the only one an admin can act on.
const (
	ShopOrderAwaitingReceipt = "awaiting_receipt"
	ShopOrderPending         = "pending"
	ShopOrderApproved        = "approved"
	ShopOrderRejected        = "rejected"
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
	// ReceiptFileID is the Telegram file id of the buyer's payment photo; it is
	// set when the order leaves awaiting_receipt for pending.
	ReceiptFileID string `json:"receiptFileId" gorm:"column:receipt_file_id"`
	// PaidFromWallet marks an order the buyer already paid from their balance, so
	// it needs no receipt and a rejection has to refund the wallet.
	PaidFromWallet bool  `json:"paidFromWallet" gorm:"column:paid_from_wallet;default:false"`
	CreatedAt      int64 `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt      int64 `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopOrder) TableName() string { return "shop_orders" }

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
	ShopWalletTopup    = "topup"
	ShopWalletOrder    = "order"
	ShopWalletRefund   = "refund"
	ShopWalletCashback = "cashback"
	ShopWalletAdjust   = "adjust"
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
	Status        string `json:"status" gorm:"index;default:awaiting_receipt"`
	CreatedAt     int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt     int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopTopup) TableName() string { return "shop_topups" }

// A top-up walks the same statuses as an order: it waits for the buyer's photo,
// then for an admin, and only an approved one moves money.
func (t *ShopTopup) AwaitingReceipt() bool { return t.Status == ShopOrderAwaitingReceipt }
