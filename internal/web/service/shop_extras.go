package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
)

// TermsHash fingerprints the trimmed terms text. Any edit changes the hash and
// so asks every user to accept the new revision.
func TermsHash(text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(text)))
	return hex.EncodeToString(sum[:])
}

// TermsStatus reports whether terms are required, their text, and whether the
// given Telegram user already accepted the current revision.
func (s *ShopService) TermsStatus(tgUserID int64) (enabled bool, text string, accepted bool, err error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return false, "", false, err
	}
	if !cfg.TermsEnable || strings.TrimSpace(cfg.TermsText) == "" {
		return false, "", true, nil
	}
	text = cfg.TermsText
	if tgUserID <= 0 {
		return true, text, false, nil
	}
	hash := TermsHash(text)
	db := database.GetDB()
	if db == nil {
		return true, text, false, nil
	}
	var count int64
	if err := db.Model(&model.TermsAcceptance{}).
		Where("tg_user_id = ? AND terms_hash = ?", tgUserID, hash).
		Count(&count).Error; err != nil {
		return true, text, false, err
	}
	return true, text, count > 0, nil
}

// AcceptCurrentTerms records the user's acceptance of the shop's current terms.
// It is idempotent and silently does nothing when terms are switched off.
func (s *ShopService) AcceptCurrentTerms(tgUserID int64) error {
	if tgUserID <= 0 {
		return errors.New("invalid telegram user id")
	}
	enabled, text, accepted, err := s.TermsStatus(tgUserID)
	if err != nil || !enabled || accepted {
		return err
	}
	db := database.GetDB()
	if db == nil {
		return errors.New("database is not ready")
	}
	row := model.TermsAcceptance{TgUserID: tgUserID, TermsHash: TermsHash(text), AcceptedAt: time.Now().UnixMilli()}
	if err := db.Create(&row).Error; err != nil && !isShopDuplicateKey(err) {
		return err
	}
	return nil
}

// ExtractSubIDFromSubscriptionLink pulls the subscription token out of a pasted
// subscription URL such as http://host:2096/sub/<token> or a custom sub path.
// It also accepts a bare token when it does not look like a URL.
func ExtractSubIDFromSubscriptionLink(input string) string {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") && !strings.Contains(raw, "/") && !strings.Contains(raw, "?") {
		return raw
	}
	// Strip query/fragment and split the path; the token is the segment right
	// after a subscription route ("sub", "sub-xxx", "json", "clash", ...).
	clean := raw
	if idx := strings.IndexAny(clean, "?#"); idx >= 0 {
		clean = clean[:idx]
	}
	if idx := strings.Index(clean, "://"); idx >= 0 {
		clean = clean[idx+3:]
		if slash := strings.Index(clean, "/"); slash >= 0 {
			clean = clean[slash:]
		} else {
			return ""
		}
	}
	clean = strings.Trim(clean, "/")
	if clean == "" {
		return ""
	}
	parts := strings.Split(clean, "/")
	for i := 0; i < len(parts)-1; i++ {
		part := strings.ToLower(strings.TrimSpace(parts[i]))
		if part == "sub" || strings.HasPrefix(part, "sub-") || part == "json" ||
			part == "clash" || part == "mihomo" || part == "clash-legacy" || part == "subscription" {
			return strings.TrimSpace(parts[i+1])
		}
	}
	// Fall back to the last non-empty path segment.
	for i := len(parts) - 1; i >= 0; i-- {
		if part := strings.TrimSpace(parts[i]); part != "" {
			return part
		}
	}
	return ""
}

// CleanupExpiredServices deletes clients whose expiry time is older than the
// configured grace period. It returns the number of removed clients.
func (s *ShopService) CleanupExpiredServices(now time.Time) (int, error) {
	cfg, err := s.GetConfig()
	if err != nil {
		return 0, err
	}
	if !cfg.ExpiredCleanupEnable {
		return 0, nil
	}
	db := database.GetDB()
	if db == nil {
		return 0, errors.New("database is not ready")
	}
	days := cfg.ExpiredCleanupDays
	if days < 0 {
		days = 0
	}
	cutoff := now.AddDate(0, 0, -days).UnixMilli()
	var emails []string
	if err := db.Model(&model.ClientRecord{}).
		Where("expiry_time > 0 AND expiry_time <= ?", cutoff).
		Order("id ASC").Limit(500).
		Pluck("email", &emails).Error; err != nil {
		return 0, err
	}
	if len(emails) == 0 {
		return 0, nil
	}
	clientService := ClientService{}
	inboundService := InboundService{}
	result, needRestart, err := clientService.BulkDelete(&inboundService, emails, false)
	if err != nil {
		return 0, err
	}
	if needRestart {
		xrayService := XrayService{}
		xrayService.SetToNeedRestart()
	}
	removed := result.Deleted
	if removed == 0 && len(emails) > 0 {
		removed = len(emails)
	}
	logger.Infof("shop: expired cleanup removed %d client(s) older than %d day(s)", removed, days)
	return removed, nil
}
