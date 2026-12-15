package service

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

var (
	ErrSupportTicketNotFound = errors.New("support ticket not found")
	ErrSupportTicketClosed   = errors.New("support ticket is closed")
	ErrSupportInvalidDept    = errors.New("unknown support department")
	ErrSupportEmptyMessage   = errors.New("message can not be empty")
	ErrSupportMessageTooLong = errors.New("message is too long")
)

// SupportService manages customer support tickets and their message threads.
type SupportService struct{}

// ValidTicketDepartment reports whether department is one the bot offers.
func ValidTicketDepartment(department string) bool {
	switch department {
	case model.TicketDeptTechnical, model.TicketDeptBilling, model.TicketDeptSales, model.TicketDeptOutage:
		return true
	}
	return false
}

// CreateTicket opens a ticket with its first message. The message also becomes
// the ticket's subject line so the admin list is readable at a glance.
func (s *SupportService) CreateTicket(tgUserID int64, tgUsername, department, body string) (*model.SupportTicket, error) {
	if tgUserID <= 0 {
		return nil, errors.New("invalid telegram user id")
	}
	department = strings.ToLower(strings.TrimSpace(department))
	if !ValidTicketDepartment(department) {
		return nil, ErrSupportInvalidDept
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, ErrSupportEmptyMessage
	}
	if len([]rune(body)) > 4000 {
		return nil, ErrSupportMessageTooLong
	}
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	subject := body
	if runes := []rune(subject); len(runes) > 80 {
		subject = string(runes[:80]) + "…"
	}
	now := time.Now().UnixMilli()
	ticket := &model.SupportTicket{
		TgUserID:   tgUserID,
		TgUsername: strings.TrimSpace(tgUsername),
		Department: department,
		Subject:    subject,
		Status:     model.TicketStatusOpen,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(ticket).Error; err != nil {
			return err
		}
		return tx.Create(&model.SupportTicketMessage{
			TicketID:  ticket.Id,
			FromAdmin: false,
			Author:    strings.TrimSpace(tgUsername),
			Body:      body,
			CreatedAt: now,
		}).Error
	}); err != nil {
		return nil, err
	}
	return ticket, nil
}

// ListTickets returns tickets newest-updated first, optionally filtered by
// status and department.
func (s *SupportService) ListTickets(status, department string, limit int) ([]model.SupportTicket, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := db.Model(&model.SupportTicket{})
	if status = strings.TrimSpace(status); status != "" {
		q = q.Where("status = ?", status)
	}
	if department = strings.TrimSpace(department); department != "" {
		q = q.Where("department = ?", department)
	}
	rows := make([]model.SupportTicket, 0, limit)
	if err := q.Order("updated_at DESC, id DESC").Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// ListTicketsByUser returns one customer's own tickets.
func (s *SupportService) ListTicketsByUser(tgUserID int64, limit int) ([]model.SupportTicket, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows := make([]model.SupportTicket, 0, limit)
	err := db.Where("tg_user_id = ?", tgUserID).
		Order("updated_at DESC, id DESC").Limit(limit).Find(&rows).Error
	return rows, err
}

// GetTicket loads one ticket.
func (s *SupportService) GetTicket(id int) (*model.SupportTicket, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	ticket := &model.SupportTicket{}
	if err := db.First(ticket, "id = ?", id).Error; err != nil {
		if database.IsNotFound(err) {
			return nil, ErrSupportTicketNotFound
		}
		return nil, err
	}
	return ticket, nil
}

// TicketMessages returns a ticket's messages oldest first.
func (s *SupportService) TicketMessages(ticketID int) ([]model.SupportTicketMessage, error) {
	db := database.GetDB()
	if db == nil {
		return nil, errors.New("database is not ready")
	}
	rows := make([]model.SupportTicketMessage, 0)
	err := db.Where("ticket_id = ?", ticketID).Order("id ASC").Find(&rows).Error
	return rows, err
}

// AddTicketMessage appends a customer or admin message. A closed thread refuses
// new messages until it is reopened.
func (s *SupportService) AddTicketMessage(ticketID int, fromAdmin bool, author, body string) (*model.SupportTicket, *model.SupportTicketMessage, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, nil, ErrSupportEmptyMessage
	}
	if len([]rune(body)) > 4000 {
		return nil, nil, ErrSupportMessageTooLong
	}
	db := database.GetDB()
	if db == nil {
		return nil, nil, errors.New("database is not ready")
	}
	ticket := &model.SupportTicket{}
	if err := db.First(ticket, "id = ?", ticketID).Error; err != nil {
		if database.IsNotFound(err) {
			return nil, nil, ErrSupportTicketNotFound
		}
		return nil, nil, err
	}
	if ticket.Status == model.TicketStatusClosed {
		return ticket, nil, ErrSupportTicketClosed
	}
	now := time.Now().UnixMilli()
	message := &model.SupportTicketMessage{
		TicketID:  ticket.Id,
		FromAdmin: fromAdmin,
		Author:    strings.TrimSpace(author),
		Body:      body,
		CreatedAt: now,
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(message).Error; err != nil {
			return err
		}
		return tx.Model(&model.SupportTicket{}).Where("id = ?", ticket.Id).
			Updates(map[string]any{"updated_at": now}).Error
	}); err != nil {
		return ticket, nil, err
	}
	ticket.UpdatedAt = now
	if fromAdmin {
		NotifyBotUser(ticket.TgUserID, "💬 پشتیبانی #"+strconv.Itoa(ticket.Id)+":\n"+body)
	}
	return ticket, message, nil
}

// SetTicketStatus opens or closes a ticket.
func (s *SupportService) SetTicketStatus(id int, status string) error {
	status = strings.ToLower(strings.TrimSpace(status))
	if status != model.TicketStatusOpen && status != model.TicketStatusClosed {
		return errors.New("status must be open or closed")
	}
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	res := db.Model(&model.SupportTicket{}).Where("id = ?", id).
		Updates(map[string]any{"status": status, "updated_at": time.Now().UnixMilli()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrSupportTicketNotFound
	}
	return nil
}

// DeleteTicket removes a ticket and its messages.
func (s *SupportService) DeleteTicket(id int) error {
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("ticket_id = ?", id).Delete(&model.SupportTicketMessage{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ?", id).Delete(&model.SupportTicket{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrSupportTicketNotFound
		}
		return nil
	})
}

var (
	botNotifierMu sync.RWMutex
	botNotifier   func(tgUserID int64, text string)
)

// RegisterBotUserNotifier lets the Telegram bot deliver service-originated
// messages (admin ticket replies, PayG balance alerts) to customers.
func RegisterBotUserNotifier(fn func(tgUserID int64, text string)) {
	botNotifierMu.Lock()
	botNotifier = fn
	botNotifierMu.Unlock()
}

// NotifyBotUser sends one plain message to a customer when the bot is running.
func NotifyBotUser(tgUserID int64, text string) {
	if tgUserID <= 0 || strings.TrimSpace(text) == "" {
		return
	}
	botNotifierMu.RLock()
	fn := botNotifier
	botNotifierMu.RUnlock()
	if fn != nil {
		fn(tgUserID, text)
	}
}
