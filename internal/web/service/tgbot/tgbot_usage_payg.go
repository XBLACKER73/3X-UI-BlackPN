package tgbot

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/util/common"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Usage-based PayG callbacks. The existing cbPayg family belongs to the prepaid
// package builder; this family bills actual usage from the wallet.
const (
	cbUsagePayg         = "usage_payg"
	cbUsagePaygActivate = "usage_payg_activate"
	cbUsagePaygHistory  = "usage_payg_history"

	cbUsagePaygAdmin       = "usage_payg_admin"
	cbUsagePaygAdminToggle = "usage_payg_admin_toggle"
	usagePaygAdminEdit     = "usage_payg_edit:"
	usagePaygStateEdit     = "awaiting_usage_payg_edit:"
	usagePaygFieldMax      = "max"
	usagePaygFieldPanel    = "panel"
	usagePaygFieldCycle    = "cycle"
	usagePaygFieldLow      = "low"

	usagePaygSuspendPrefix = "payg_suspend:"
	usagePaygResumePrefix  = "payg_resume:"
)

func usagePaygStatusLabel(t *Tgbot, status string) string {
	if status == model.PaygServiceSuspended {
		return t.botText("tgbot.messages.paygUsageSuspended", "تعلیق\u200cشده")
	}
	return t.botText("tgbot.messages.paygUsageActive", "فعال")
}

// screenUsagePayg shows a customer's wallet-billed PayG services, their current
// cycle usage, and the activation/history controls. Admins see every service
// with suspend/resume controls.
func (t *Tgbot) screenUsagePayg(chatID, userID int64, isAdmin bool) {
	settings, err := service.GetUsagePaygSettings()
	if err != nil || (!settings.Enabled && !isAdmin) || (isAdmin && len(settings.Rates) == 0 && !settings.Enabled) {
		t.renderScreen(chatID, t.newScreen("shop",
			t.botText("tgbot.messages.paygUsageDisabled", "💤 پرداخت به\u200cازای مصرف (PayG) در حال حاضر غیرفعال است.")))
		return
	}
	cfg, err := t.shopService.GetConfig()
	if err != nil || !cfg.WalletEnable {
		t.renderScreen(chatID, t.newScreen("shop",
			t.botText("tgbot.messages.paygUsageWalletOff", "💳 برای استفاده از پرداخت به\u200cازای مصرف، کیف پول باید فعال باشد.")))
		return
	}
	var subs []model.PaygSubscription
	if isAdmin {
		subs, err = t.shopService.ListPaygSubscriptions(0)
	} else {
		subs, err = t.shopService.ListPaygSubscriptions(userID)
	}
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	balance, _ := t.shopService.WalletBalance(userID)

	var b strings.Builder
	b.WriteString(t.botText("tgbot.messages.paygUsageTitle", "📈 پرداخت به\u200cازای مصرف (PayG)"))
	b.WriteString("\r\n")
	if isAdmin {
		b.WriteString(t.botText("tgbot.messages.paygUsageAdminHint",
			"در این بخش سرویس\u200cهای PayG همه کاربران و امکان تعلیق/فعال\u200cسازی آن\u200cها نمایش داده می\u200cشود."))
	} else {
		b.WriteString(t.botTextParams("tgbot.messages.paygUsageWalletLine",
			fmt.Sprintf("💰 موجودی کیف پول: %s", common.FormatTraffic(balance)),
			"Balance=="+common.FormatTraffic(balance)))
		b.WriteString(t.botTextParams("tgbot.messages.paygUsageLimitLine",
			fmt.Sprintf("📦 سرویس\u200cهای فعال/تعلیق: %d از %d", len(subs), settings.MaxServicesPerUser),
			"Count=="+strconv.Itoa(len(subs)), "Max=="+strconv.Itoa(settings.MaxServicesPerUser)))
	}
	b.WriteString("\r\n\r\n")
	if len(subs) == 0 {
		b.WriteString(t.botText("tgbot.messages.paygUsageNoServices", "هنوز سرویس PayG ندارید."))
		b.WriteString("\r\n")
	} else {
		shown := 0
		for i := range subs {
			if shown >= 10 {
				break
			}
			sub := &subs[i]
			shown++
			usage, _ := t.shopService.CurrentUsagePaygBytes(sub)
			if strings.TrimSpace(sub.RateKey) != "" {
				fmt.Fprintf(&b, "🔹 #%d — %s — %s\r\n", sub.Id, usagePaygStatusLabel(t, sub.Status), sub.RateKey)
			} else {
				fmt.Fprintf(&b, "🔹 #%d — %s\r\n", sub.Id, usagePaygStatusLabel(t, sub.Status))
			}
			if isAdmin {
				fmt.Fprintf(&b, "👤 %s\r\n", strconv.FormatInt(sub.TgUserID, 10))
			}
			fmt.Fprintf(&b, "📧 %s\r\n", sub.Email)
			b.WriteString(t.botTextParams("tgbot.messages.paygUsageNow",
				fmt.Sprintf("📊 مصرف دوره جاری: %s", common.FormatTraffic(usage)),
				"Usage=="+common.FormatTraffic(usage)))
			b.WriteString("\r\n\r\n")
		}
	}

	rows := [][]telego.InlineKeyboardButton{}
	if isAdmin {
		for i := range subs {
			if i >= 8 {
				break
			}
			sub := subs[i]
			idStr := strconv.Itoa(sub.Id)
			if sub.Status == model.PaygServiceSuspended {
				rows = append(rows, tu.InlineKeyboardRow(
					t.btnLabel("tgbot.buttons.paygUsageResume",
						fmt.Sprintf("▶️ فعال\u200cسازی #%d", sub.Id),
						usagePaygResumePrefix+idStr, "Id=="+idStr)))
			} else {
				rows = append(rows, tu.InlineKeyboardRow(
					t.btnLabel("tgbot.buttons.paygUsageSuspend",
						fmt.Sprintf("⏸ تعلیق #%d", sub.Id),
						usagePaygSuspendPrefix+idStr, "Id=="+idStr)))
			}
		}
	} else if len(subs) < settings.MaxServicesPerUser {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.paygUsageActivate", "➕ فعال\u200cسازی سرویس PayG", cbUsagePaygActivate)))
	}
	rows = append(rows, tu.InlineKeyboardRow(
		t.btnLabel("tgbot.buttons.paygUsageHistory", "🧾 تاریخچه کسورات", cbUsagePaygHistory)))
	rows = append(rows, t.walletButtonRow()...)
	t.renderScreen(chatID, t.newScreen("shop", strings.TrimRight(b.String(), "\r\n"), rows...))
}

// screenUsagePaygHistory lists the wallet deductions recorded for PayG cycles.
func (t *Tgbot) screenUsagePaygHistory(chatID, userID int64, isAdmin bool) {
	filterUser := userID
	if isAdmin {
		filterUser = 0
	}
	invoices, err := t.shopService.PaygInvoices(0, filterUser, 20)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	var b strings.Builder
	b.WriteString(t.botText("tgbot.messages.paygUsageHistoryTitle", "🧾 تاریخچه کسورات PayG"))
	b.WriteString("\r\n\r\n")
	if len(invoices) == 0 {
		b.WriteString(t.botText("tgbot.messages.paygUsageHistoryEmpty", "هنوز صورتحسابی ثبت نشده است."))
	} else {
		for _, inv := range invoices {
			statusLine := t.botText("tgbot.messages.paygUsageInvoicePaid", "تسویه\u200cشده")
			if inv.Suspended {
				statusLine = t.botText("tgbot.messages.paygUsageInvoiceSuspended", "تعلیق به دلیل کمبود موجودی")
			}
			fmt.Fprintf(&b, "#%d — %s\r\n", inv.Id, time.UnixMilli(inv.CreatedAt).Format("2006-01-02 15:04"))
			if isAdmin {
				fmt.Fprintf(&b, "👤 %s\r\n", strconv.FormatInt(inv.TgUserID, 10))
			}
			fmt.Fprintf(&b, "📧 %s\r\n", inv.Email)
			fmt.Fprintf(&b, "📊 %s | %s: %d\r\n",
				common.FormatTraffic(inv.TrafficBytes), t.botText("tgbot.messages.paygUsageDays", "روز"), inv.Days)
			b.WriteString(t.botTextParams("tgbot.messages.paygUsageInvoiceAmount",
				fmt.Sprintf("💳 مبلغ: %d | کسر شده: %d | موجودی پس از کسر: %d", inv.Amount, inv.Charged, inv.BalanceAfter),
				"Amount=="+strconv.FormatInt(inv.Amount, 10),
				"Charged=="+strconv.FormatInt(inv.Charged, 10),
				"Balance=="+strconv.FormatInt(inv.BalanceAfter, 10)))
			b.WriteString("\r\n")
			b.WriteString(statusLine)
			b.WriteString("\r\n\r\n")
		}
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbUsagePayg)),
	}
	t.renderScreen(chatID, t.newScreen("shop", strings.TrimRight(b.String(), "\r\n"), rows...))
}

func usagePaygErrorText(t *Tgbot, err error) string {
	switch {
	case errors.Is(err, service.ErrUsagePaygOff):
		return t.botText("tgbot.messages.paygUsageDisabled", "💤 پرداخت به\u200cازای مصرف (PayG) در حال حاضر غیرفعال است.")
	case errors.Is(err, service.ErrUsagePaygWallet):
		return t.botText("tgbot.messages.paygUsageWalletOff", "💳 برای استفاده از پرداخت به\u200cازای مصرف، کیف پول باید فعال باشد.")
	case errors.Is(err, service.ErrUsagePaygLimit):
		return t.botText("tgbot.messages.paygUsageLimitReached",
			"⛔️ به حداکثر تعداد سرویس PayG مجاز رسیده\u200cاید.")
	case errors.Is(err, service.ErrUsagePaygNoRate):
		return t.botText("tgbot.messages.paygUsageNoRate",
			"هیچ نرخ PayG متناسبی تنظیم نشده است. با پشتیبانی تماس بگیرید.")
	case errors.Is(err, service.ErrShopNoInbound):
		return t.botText("tgbot.messages.paygUsageNoInbound",
			"هیچ اینباندی برای ارائه سرویس PayG انتخاب نشده است.")
	default:
		return t.I18nBot("tgbot.answers.errorOperation")
	}
}

// handleUsagePaygCallback owns the usage-based PayG callback tokens.
func (t *Tgbot) handleUsagePaygCallback(chatID int64, actor chatUser, callbackQuery *telego.CallbackQuery, isAdmin bool) bool {
	data := callbackQuery.Data
	switch {
	case data == cbUsagePayg:
		t.answerSilent(callbackQuery.ID)
		t.screenUsagePayg(chatID, actor.userID, isAdmin)
		return true
	case data == cbUsagePaygAdmin:
		if !isAdmin {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.answerSilent(callbackQuery.ID)
		t.screenUsagePaygAdmin(chatID)
		return true
	case data == cbUsagePaygAdminToggle:
		if !isAdmin {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.toggleUsagePaygAdmin(chatID, callbackQuery.ID)
		return true
	case strings.HasPrefix(data, usagePaygAdminEdit):
		if !isAdmin {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		field := strings.TrimPrefix(data, usagePaygAdminEdit)
		t.answerSilent(callbackQuery.ID)
		t.askUsagePaygAdminField(actor, field)
		return true
	case data == cbUsagePaygHistory:
		t.answerSilent(callbackQuery.ID)
		t.screenUsagePaygHistory(chatID, actor.userID, isAdmin)
		return true
	case data == cbUsagePaygActivate:
		if isAdmin {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.botText("tgbot.messages.paygUsageAdminOnly", "این گزینه فقط برای کاربران است."))
			return true
		}
		sub, err := t.shopService.ProvisionUsagePayg(actor.userID)
		if err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, usagePaygErrorText(t, err))
			return true
		}
		t.answerSilent(callbackQuery.ID)
		t.sendNotice(actor.chatID, t.botTextParams("tgbot.messages.paygUsageProvisioned",
			fmt.Sprintf("✅ سرویس PayG #%d فعال شد (%s). کانفیگ شما در بخش «سرویس\u200cهای من» قابل مشاهده است.", sub.Id, sub.Email),
			"Id=="+strconv.Itoa(sub.Id), "Email=="+sub.Email))
		t.screenUsagePayg(chatID, actor.userID, false)
		return true
	case strings.HasPrefix(data, usagePaygSuspendPrefix), strings.HasPrefix(data, usagePaygResumePrefix):
		if !isAdmin {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		suspending := strings.HasPrefix(data, usagePaygSuspendPrefix)
		raw := strings.TrimPrefix(data, usagePaygSuspendPrefix)
		if !suspending {
			raw = strings.TrimPrefix(data, usagePaygResumePrefix)
		}
		id, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		if suspending {
			err = t.shopService.SuspendPaygSubscription(id)
		} else {
			err = t.shopService.ResumePaygSubscription(id)
		}
		if err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.answerSilent(callbackQuery.ID)
		t.screenUsagePayg(chatID, actor.userID, true)
		return true
	}
	return false
}

// screenUsagePaygAdmin shows the usage-based PayG master switches and the rates
// the panel configured, with typed edit buttons for the scalar settings.
func (t *Tgbot) screenUsagePaygAdmin(chatID int64) {
	settings, err := service.GetUsagePaygSettings()
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	status := t.botText("tgbot.messages.shopStatusDisabled", "غیرفعال")
	toggleKey := "tgbot.buttons.paygToggleOn"
	if settings.Enabled {
		status = t.botText("tgbot.messages.shopStatusEnabled", "فعال")
		toggleKey = "tgbot.buttons.paygToggleOff"
	}
	panel := strings.TrimSpace(settings.PanelServerID)
	if panel == "" {
		panel = t.botText("tgbot.noValue", "—")
	}
	var b strings.Builder
	b.WriteString(t.botText("tgbot.messages.paygUsageAdminTitle", "📈 تنظیمات PayG مصرفی"))
	b.WriteString("\r\n\r\n")
	fmt.Fprintf(&b, "%s: %s\r\n",
		t.botText("tgbot.messages.ticketStatus", "وضعیت"), status)
	b.WriteString(t.botTextParams("tgbot.messages.paygUsageAdminMax",
		fmt.Sprintf("📦 حداکثر سرویس هر کاربر: %d", settings.MaxServicesPerUser),
		"Max=="+strconv.Itoa(settings.MaxServicesPerUser)))
	b.WriteString("\r\n")
	b.WriteString(t.botTextParams("tgbot.messages.paygUsageAdminCycle",
		fmt.Sprintf("⏱ دوره صورتحساب: %d ثانیه", settings.CycleSeconds),
		"Seconds=="+strconv.Itoa(settings.CycleSeconds)))
	b.WriteString("\r\n")
	b.WriteString(t.botTextParams("tgbot.messages.paygUsageAdminLow",
		fmt.Sprintf("🔔 آستانه هشدار کم\u200cموجودی: %d", settings.LowBalanceThreshold),
		"Threshold=="+strconv.FormatInt(settings.LowBalanceThreshold, 10)))
	b.WriteString("\r\n")
	b.WriteString(t.botTextParams("tgbot.messages.paygUsageAdminPanel",
		fmt.Sprintf("🖥 شناسه پنل: %s", panel), "Panel=="+panel))
	b.WriteString("\r\n\r\n")
	if len(settings.Rates) == 0 {
		b.WriteString(t.botText("tgbot.messages.paygUsageAdminNoRates",
			"هنوز هیچ نرخی تعریف نشده است. نرخ\u200cها را از پنل وب تنظیم کنید."))
	} else {
		b.WriteString(t.botText("tgbot.messages.paygUsageAdminRates", "💲 نرخ\u200cهای تعریف\u200cشده:"))
		b.WriteString("\r\n")
		for _, rate := range settings.Rates {
			scope := []string{}
			if rate.PanelServerID != "" {
				scope = append(scope, "panel="+rate.PanelServerID)
			}
			if rate.GroupName != "" {
				scope = append(scope, "group="+rate.GroupName)
			}
			if rate.InboundID > 0 {
				scope = append(scope, "inbound="+strconv.Itoa(rate.InboundID))
			}
			scopeText := "default"
			if len(scope) > 0 {
				scopeText = strings.Join(scope, ",")
			}
			fmt.Fprintf(&b, "• %s (%s): GB=%d, day=%d, extraUser=%d\r\n",
				rate.Key, scopeText, rate.PricePerGB, rate.PricePerDay, rate.PricePerExtraUser)
		}
	}
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btnLabel(toggleKey, "🔄 تغییر وضعیت", cbUsagePaygAdminToggle)),
		tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.paygUsageAdminMax", "📦 حداکثر سرویس", usagePaygAdminEdit+usagePaygFieldMax),
			t.btnLabel("tgbot.buttons.paygUsageAdminCycle", "⏱ دوره صورتحساب", usagePaygAdminEdit+usagePaygFieldCycle),
		),
		tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.paygUsageAdminLow", "🔔 آستانه کم\u200cموجودی", usagePaygAdminEdit+usagePaygFieldLow),
			t.btnLabel("tgbot.buttons.paygUsageAdminPanel", "🖥 شناسه پنل", usagePaygAdminEdit+usagePaygFieldPanel),
		),
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbShopSettings)),
	}
	t.renderScreen(chatID, t.newScreen("shopSettings", strings.TrimRight(b.String(), "\r\n"), rows...))
}

func (t *Tgbot) toggleUsagePaygAdmin(chatID int64, callbackID string) {
	settings, err := service.GetUsagePaygSettings()
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	updated := *settings
	updated.Enabled = !settings.Enabled
	if err := service.SaveUsagePaygSettings(updated); err != nil {
		t.sendCallbackAnswerTgBot(callbackID, usagePaygErrorText(t, err))
		t.screenUsagePaygAdmin(chatID)
		return
	}
	t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.messages.shopSettingsSaved"))
	t.screenUsagePaygAdmin(chatID)
}

func (t *Tgbot) askUsagePaygAdminField(actor chatUser, field string) {
	var prompt string
	switch field {
	case usagePaygFieldMax:
		prompt = t.botText("tgbot.messages.paygUsageAskMax",
			"📦 حداکثر تعداد سرویس PayG هر کاربر را وارد کنید (مثلاً 5):")
	case usagePaygFieldCycle:
		prompt = t.botText("tgbot.messages.paygUsageAskCycle",
			"⏱ دوره صورتحساب را به ثانیه وارد کنید (مثلاً 600):")
	case usagePaygFieldLow:
		prompt = t.botText("tgbot.messages.paygUsageAskLow",
			"🔔 آستانه هشدار کم\u200cموجودی را وارد کنید (0 = خاموش):")
	case usagePaygFieldPanel:
		prompt = t.botText("tgbot.messages.paygUsageAskPanel",
			"🖥 شناسه پنل را وارد کنید (برای پیش\u200cفرض - بفرستید):")
	default:
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	userStateMgr.set(actor, usagePaygStateEdit+field)
	t.renderScreen(actor.chatID, t.newScreen("shopSettings", prompt,
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbUsagePaygAdmin))))
}

func (t *Tgbot) saveUsagePaygAdminInput(message *telego.Message, actor chatUser, field string) {
	raw := strings.TrimSpace(message.Text)
	settings, err := service.GetUsagePaygSettings()
	if err != nil {
		userStateMgr.clear(actor)
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	updated := *settings
	invalid := false
	switch field {
	case usagePaygFieldPanel:
		if raw == "-" {
			raw = ""
		}
		updated.PanelServerID = raw
	default:
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || value < 0 {
			invalid = true
			break
		}
		switch field {
		case usagePaygFieldMax:
			updated.MaxServicesPerUser = int(value)
		case usagePaygFieldCycle:
			updated.CycleSeconds = int(value)
		case usagePaygFieldLow:
			updated.LowBalanceThreshold = value
		default:
			invalid = true
		}
	}
	if invalid {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopInvalidValue"))
		return
	}
	if err := service.SaveUsagePaygSettings(updated); err != nil {
		t.deleteIncoming(message)
		t.sendNotice(message.Chat.ID, usagePaygErrorText(t, err))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.sendNotice(message.Chat.ID, t.I18nBot("tgbot.messages.shopSettingsSaved"))
	t.screenUsagePaygAdmin(message.Chat.ID)
}

// watchUsagePayg runs the usage billing cycle while the bot is alive. Each
// service keeps its own payg_cycle_seconds, so the ticker only decides how
// often due services are checked.
func (t *Tgbot) watchUsagePayg(ctx context.Context) {
	defer botWG.Done()
	first := time.NewTimer(30 * time.Second)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		t.runUsagePaygTick()
	}
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.runUsagePaygTick()
		}
	}
}

func (t *Tgbot) runUsagePaygTick() {
	billed, err := t.shopService.RunUsagePaygBilling(time.Now())
	if err != nil {
		logger.Warning("tgbot: usage payg billing failed:", err)
		return
	}
	if billed > 0 {
		logger.Infof("tgbot: usage payg billed %d service(s)", billed)
	}
}

// watchExpiredCleanup removes clients past their expiry and grace window when
// the owner switched automatic cleanup on.
func (t *Tgbot) watchExpiredCleanup(ctx context.Context) {
	defer botWG.Done()
	first := time.NewTimer(time.Minute)
	defer first.Stop()
	select {
	case <-ctx.Done():
		return
	case <-first.C:
		t.runExpiredCleanupTick()
	}
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			t.runExpiredCleanupTick()
		}
	}
}

func (t *Tgbot) runExpiredCleanupTick() {
	removed, err := t.shopService.CleanupExpiredServices(time.Now())
	if err != nil {
		logger.Warning("tgbot: expired cleanup failed:", err)
		return
	}
	if removed > 0 {
		logger.Infof("tgbot: expired cleanup removed %d client(s)", removed)
	}
}
