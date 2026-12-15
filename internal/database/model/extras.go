package model

// AuditLog is one state-changing panel request recorded for the owner's audit trail.
type AuditLog struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	UserId    int    `json:"userId" gorm:"column:user_id;index:idx_audit_logs_user_id"`
	Username  string `json:"username" gorm:"column:username"`
	Method    string `json:"method" gorm:"column:method"`
	Path      string `json:"path" gorm:"column:path;index:idx_audit_logs_path"`
	Status    int    `json:"status" gorm:"column:status"`
	IP        string `json:"ip" gorm:"column:ip"`
	CreatedAt int64  `json:"createdAt" gorm:"column:created_at;index:idx_audit_logs_created_at;autoCreateTime:milli"`
}

func (AuditLog) TableName() string { return "audit_logs" }

// Support ticket departments and statuses.
const (
	TicketDeptTechnical = "technical"
	TicketDeptBilling   = "billing"
	TicketDeptSales     = "sales"
	TicketDeptOutage    = "outage"

	TicketStatusOpen   = "open"
	TicketStatusClosed = "closed"
)

// SupportTicket is one customer conversation with support. Outage reports use
// the same thread with Department set to TicketDeptOutage.
type SupportTicket struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TgUserID   int64  `json:"tgUserId" gorm:"column:tg_user_id;index:idx_support_tickets_tg_user_id"`
	TgUsername string `json:"tgUsername" gorm:"column:tg_username"`
	Department string `json:"department" gorm:"column:department;type:varchar(32);not null;default:'technical'"`
	Subject    string `json:"subject" gorm:"column:subject;type:text"`
	Status     string `json:"status" gorm:"column:status;type:varchar(16);not null;default:'open';index:idx_support_tickets_status"`
	CreatedAt  int64  `json:"createdAt" gorm:"column:created_at;autoCreateTime:milli;index:idx_support_tickets_created_at"`
	UpdatedAt  int64  `json:"updatedAt" gorm:"column:updated_at;autoUpdateTime:milli"`
}

func (SupportTicket) TableName() string { return "support_tickets" }

// SupportTicketMessage is one message in a support thread. FromAdmin marks the
// admin side; AuthorID carries the panel user id (0 for bot admins).
type SupportTicketMessage struct {
	Id        int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TicketID  int    `json:"ticketId" gorm:"column:ticket_id;index:idx_support_messages_ticket_id"`
	FromAdmin bool   `json:"fromAdmin" gorm:"column:from_admin;not null;default:false"`
	Author    string `json:"author" gorm:"column:author"`
	Body      string `json:"body" gorm:"column:body;type:text;not null"`
	CreatedAt int64  `json:"createdAt" gorm:"column:created_at;autoCreateTime:milli"`
}

func (SupportTicketMessage) TableName() string { return "support_ticket_messages" }

// TermsAcceptance records that a Telegram user accepted a specific revision of
// the shop's terms. TermsHash is the SHA-256 of the trimmed terms text, so an
// edit to the text requires a fresh acceptance.
type TermsAcceptance struct {
	Id         int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TgUserID   int64  `json:"tgUserId" gorm:"column:tg_user_id;uniqueIndex:idx_terms_acceptances_user_hash"`
	TermsHash  string `json:"termsHash" gorm:"column:terms_hash;uniqueIndex:idx_terms_acceptances_user_hash"`
	AcceptedAt int64  `json:"acceptedAt" gorm:"column:accepted_at;autoCreateTime:milli"`
}

func (TermsAcceptance) TableName() string { return "terms_acceptances" }

// PayG service states. Only an active service is billed; a suspended one stays
// provisioned but is skipped until an admin (or the owner after a top-up) resumes it.
const (
	PaygServiceActive    = "active"
	PaygServiceSuspended = "suspended"
)

// PaygSubscription tracks a service provisioned through Pay As You Go so the
// usage-based billing cycle can charge only those services from the wallet.
type PaygSubscription struct {
	Id                int    `json:"id" gorm:"primaryKey;autoIncrement"`
	TgUserID          int64  `json:"tgUserId" gorm:"column:tg_user_id;index:idx_payg_subs_tg_user"`
	Email             string `json:"email" gorm:"column:email;uniqueIndex"`
	InboundIds        string `json:"inboundIds" gorm:"column:inbound_ids;type:text"`
	GroupName         string `json:"groupName" gorm:"column:group_name"`
	PanelServerID     string `json:"panelServerId" gorm:"column:panel_server_id"`
	RateKey           string `json:"rateKey" gorm:"column:rate_key"`
	Status            string `json:"status" gorm:"column:status;default:active;index:idx_payg_subs_status"`
	ProvisionedAt     int64  `json:"provisionedAt" gorm:"column:provisioned_at"`
	LastBilledAt      int64  `json:"lastBilledAt" gorm:"column:last_billed_at"`
	LastTrafficBytes  int64  `json:"lastTrafficBytes" gorm:"column:last_traffic_bytes"`
	LastExtraUsers    int    `json:"lastExtraUsers" gorm:"column:last_extra_users"`
	LowBalanceAlerted bool   `json:"lowBalanceAlerted" gorm:"column:low_balance_alerted;default:false"`
	SuspendedAt       int64  `json:"suspendedAt" gorm:"column:suspended_at;default:0"`
	CreatedAt         int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
	UpdatedAt         int64  `json:"updatedAt" gorm:"autoUpdateTime:milli"`
}

func (PaygSubscription) TableName() string { return "payg_subscriptions" }

// PaygUsageInvoice is one billing cycle's charge for a PayG service. It doubles
// as the customer's deduction history.
type PaygUsageInvoice struct {
	Id           int    `json:"id" gorm:"primaryKey;autoIncrement"`
	ServiceID    int    `json:"serviceId" gorm:"column:service_id;index"`
	TgUserID     int64  `json:"tgUserId" gorm:"column:tg_user_id;index"`
	Email        string `json:"email" gorm:"column:email"`
	PeriodStart  int64  `json:"periodStart" gorm:"column:period_start"`
	PeriodEnd    int64  `json:"periodEnd" gorm:"column:period_end"`
	TrafficBytes int64  `json:"trafficBytes" gorm:"column:traffic_bytes"`
	ExtraUsers   int    `json:"extraUsers" gorm:"column:extra_users"`
	Days         int    `json:"days" gorm:"column:days"`
	Amount       int64  `json:"amount" gorm:"column:amount"`
	Charged      int64  `json:"charged" gorm:"column:charged"`
	BalanceAfter int64  `json:"balanceAfter" gorm:"column:balance_after"`
	Suspended    bool   `json:"suspended" gorm:"column:suspended;default:false"`
	CreatedAt    int64  `json:"createdAt" gorm:"autoCreateTime:milli"`
}

func (PaygUsageInvoice) TableName() string { return "payg_usage_invoices" }
