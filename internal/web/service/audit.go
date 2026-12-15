package service

import (
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// AuditService stores and reads the panel's administrator audit trail.
type AuditService struct{}

// Record writes one audit row. Failures are logged and swallowed so an audit
// issue never breaks the action the admin actually asked for.
func (s *AuditService) Record(entry model.AuditLog) {
	db := database.GetDB()
	if db == nil {
		return
	}
	if entry.CreatedAt == 0 {
		entry.CreatedAt = time.Now().UnixMilli()
	}
	if len(entry.Path) > 300 {
		entry.Path = entry.Path[:300]
	}
	if err := db.Create(&entry).Error; err != nil {
		logger.Warning("audit: failed to record entry:", err)
	}
}

// List returns audit entries newest first, optionally filtered by a path/method substring.
func (s *AuditService) List(limit, offset int, filter string) ([]model.AuditLog, int64, error) {
	db := database.GetDB()
	if db == nil {
		return nil, 0, nil
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	q := db.Model(&model.AuditLog{})
	filter = strings.TrimSpace(filter)
	if filter != "" {
		like := "%" + filter + "%"
		q = q.Where("path LIKE ? OR username LIKE ? OR method LIKE ?", like, like, strings.ToUpper(like))
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []model.AuditLog
	if err := q.Order("id desc").Limit(limit).Offset(offset).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	return rows, total, nil
}

// Clear removes every audit entry.
func (s *AuditService) Clear() error {
	db := database.GetDB()
	if db == nil {
		return nil
	}
	return db.Where("1 = 1").Delete(&model.AuditLog{}).Error
}

// Prune drops entries older than the given number of days; 0 disables pruning.
func (s *AuditService) Prune(days int) error {
	if days <= 0 {
		return nil
	}
	db := database.GetDB()
	if db == nil {
		return nil
	}
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	return db.Where("created_at < ?", cutoff).Delete(&model.AuditLog{}).Error
}
