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
	CreatedAt     int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt     int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (ShopOrder) TableName() string { return "shop_orders" }
