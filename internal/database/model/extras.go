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

