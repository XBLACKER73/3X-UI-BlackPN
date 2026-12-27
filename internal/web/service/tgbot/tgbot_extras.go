package tgbot

import (
	"errors"
	"fmt"
	"html"
	"strconv"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/logger"
	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// Callback data for the extra bot flows: terms, add-existing, tickets.
const (
	cbAcceptTerms  = "terms_accept"
	cbSupport      = "support"
	cbSupportNew   = "support_new"
	cbSupportMy    = "support_my"
	supportDeptPfx = "support_dept:"
	supportOpenPfx = "support_open:"
	supportRpPfx   = "support_reply:"
	supportClsPfx  = "support_close:"
	supportRopPfx  = "support_reopen:"

	supportNewStatePfx = "support_new:"
	supportUserRpState = "support_user_reply:"
	supportAdmRpState  = "support_admin_reply:"
)

// btnLabel is btn with an explicit fallback label for keys a language pack has
// not picked up yet, so a missing translation never renders an empty button.
func (t *Tgbot) btnLabel(labelKey, fallback, data string, params ...string) telego.InlineKeyboardButton {
	label := t.botTextParams(labelKey, fallback, params...)
	if strings.TrimSpace(label) == "" {
		label = fallback
	}
	return tu.InlineKeyboardButton(label).WithCallbackData(data)
}

// supportBotRow opens the in-bot support ticket menu.
func (t *Tgbot) supportBotRow() []telego.InlineKeyboardButton {
	return tu.InlineKeyboardRow(
		t.btnLabel("tgbot.buttons.support", "🎫 پشتیبانی", cbSupport))
}


// isExtrasClientCallback reports whether an extra callback is meant for a
// signed-in or public user rather than only an admin.
func isExtrasClientCallback(data string) bool {
	switch data {
	case cbSupport, cbSupportNew, cbSupportMy:
		return true
	}
	for _, prefix := range []string{supportDeptPfx, supportOpenPfx, supportRpPfx} {
		if strings.HasPrefix(data, prefix) {
			return true
		}
	}
	return false
}

func truncateRunes(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

func supportDeptLabel(t *Tgbot, dept string) string {
	switch dept {
	case model.TicketDeptTechnical:
		return t.botText("tgbot.buttons.supportDeptTechnical", "🛠 فنی")
	case model.TicketDeptBilling:
		return t.botText("tgbot.buttons.supportDeptBilling", "💳 مالی")
	case model.TicketDeptOutage:
		return t.botText("tgbot.buttons.supportDeptOutage", "🚨 گزارش قطعی")
	}
	return dept
}

func supportStatusLabel(t *Tgbot, status string) string {
	if status == model.TicketStatusClosed {
		return t.botText("tgbot.messages.ticketClosed", "بسته\u200cشده")
	}
	return t.botText("tgbot.messages.ticketOpen", "باز")
}

// screenSupport draws the customer's support entry: open a new ticket or see
// the ones they already have.
func (t *Tgbot) screenSupport(chatID, userID int64) {
	body := t.botText("tgbot.messages.supportContactIntro",
		"📞 چطور می\u200cخواهید با پشتیبانی در ارتباط باشید؟")
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.supportNew", "🎫 ثبت تیکت جدید", cbSupportNew)),
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.supportMy", "📂 تیکت\u200cهای من", cbSupportMy)),
	}
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenSupportDepartments lets the customer pick which department (or an
// outage report) the new ticket belongs to.
func (t *Tgbot) screenSupportDepartments(chatID int64) {
	body := t.botText("tgbot.messages.supportChooseDept", "🎫 بخش مورد نظر را انتخاب کنید:")
	rows := [][]telego.InlineKeyboardButton{
		tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.supportDeptTechnical", "🛠 فنی", supportDeptPfx+model.TicketDeptTechnical),
			t.btnLabel("tgbot.buttons.supportDeptBilling", "💳 مالی", supportDeptPfx+model.TicketDeptBilling),
		),
		tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.supportDeptSales", "🛒 فروش", supportDeptPfx+model.TicketDeptSales),
			t.btnLabel("tgbot.buttons.supportDeptOutage", "🚨 گزارش قطعی", supportDeptPfx+model.TicketDeptOutage),
		),
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbSupport)),
	}
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenMySupportTickets splits the customer's tickets into one row each.
func (t *Tgbot) screenMySupportTickets(chatID, userID int64) {
	support := service.SupportService{}
	tickets, err := support.ListTicketsByUser(userID, 20)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	body := t.botText("tgbot.messages.supportNoTickets", "📭 هنوز تیکتی ثبت نکرده\u200cاید.")
	rows := [][]telego.InlineKeyboardButton{}
	if len(tickets) > 0 {
		var b strings.Builder
		b.WriteString(t.botText("tgbot.messages.supportMyTickets", "📂 تیکت\u200cهای شما:"))
		b.WriteString("\r\n\r\n")
		for i, ticket := range tickets {
			if i >= 10 {
				break
			}
			idStr := strconv.Itoa(ticket.Id)
			label := fmt.Sprintf("#%d • %s • %s", ticket.Id, supportDeptLabel(t, ticket.Department), supportStatusLabel(t, ticket.Status))
			if strings.TrimSpace(ticket.Subject) != "" && len(rows) < 10 {
				label += " • " + truncateRunes(ticket.Subject, 24)
			}
			rows = append(rows, tu.InlineKeyboardRow(
				t.btnLabel("", label, supportOpenPfx+idStr)))
			fmt.Fprintf(&b, "#%d — %s — %s\r\n%s\r\n\r\n",
				ticket.Id, supportDeptLabel(t, ticket.Department), supportStatusLabel(t, ticket.Status),
				html.EscapeString(truncateRunes(ticket.Subject, 80)))
		}
		body = strings.TrimRight(b.String(), "\r\n")
	}
	rows = append(rows, tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.supportNew", "📝 تیکت جدید", cbSupportNew)))
	rows = append(rows, tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbSupport)))
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenSupportAdmin lists open tickets for the admin, newest first.
func (t *Tgbot) screenSupportAdmin(chatID int64) {
	support := service.SupportService{}
	tickets, err := support.ListTickets("", "", 30)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	body := t.botText("tgbot.messages.supportAdminNoTickets", "📭 تیکتی ثبت نشده است.")
	rows := [][]telego.InlineKeyboardButton{}
	if len(tickets) > 0 {
		var b strings.Builder
		b.WriteString(t.botText("tgbot.messages.supportAdminTickets", "🎫 تیکت\u200cهای پشتیبانی:"))
		b.WriteString("\r\n\r\n")
		for i, ticket := range tickets {
			if i >= 12 {
				break
			}
			idStr := strconv.Itoa(ticket.Id)
			label := fmt.Sprintf("#%d • %s • %s", ticket.Id, supportDeptLabel(t, ticket.Department), supportStatusLabel(t, ticket.Status))
			if ticket.TgUsername != "" {
				label += " • @" + ticket.TgUsername
			}
			rows = append(rows, tu.InlineKeyboardRow(t.btnLabel("", truncateRunes(label, 48), supportOpenPfx+idStr)))
			fmt.Fprintf(&b, "#%d — %s — %s — %s\r\n%s\r\n\r\n",
				ticket.Id, supportDeptLabel(t, ticket.Department), supportStatusLabel(t, ticket.Status),
				html.EscapeString(ticket.TgUsername), html.EscapeString(truncateRunes(ticket.Subject, 80)))
		}
		body = strings.TrimRight(b.String(), "\r\n")
	}
	t.renderScreen(chatID, t.newScreen("main", body, rows...))
}

// screenSupportTicket draws one thread and its reply/close controls. A customer
// can only open their own ticket.
func (t *Tgbot) screenSupportTicket(chatID int64, actor chatUser, ticketID int, isAdmin bool, callbackID string) {
	support := service.SupportService{}
	ticket, err := support.GetTicket(ticketID)
	if err != nil {
		if callbackID != "" {
			t.sendCallbackAnswerTgBot(callbackID, t.botText("tgbot.messages.ticketNotFound", "تیکت پیدا نشد."))
		}
		t.sendNotice(chatID, t.botText("tgbot.messages.ticketNotFound", "تیکت پیدا نشد."))
		return
	}
	if !isAdmin && ticket.TgUserID != actor.userID {
		if callbackID != "" {
			t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		}
		return
	}
	messages, err := support.TicketMessages(ticketID)
	if err != nil {
		t.sendNotice(chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "🎫 %s #%d\r\n%s: %s | %s: %s",
		t.botText("tgbot.messages.ticketTitle", "تیکت"),
		ticket.Id,
		t.botText("tgbot.messages.ticketDept", "بخش"), supportDeptLabel(t, ticket.Department),
		t.botText("tgbot.messages.ticketStatus", "وضعیت"), supportStatusLabel(t, ticket.Status))
	if ticket.TgUsername != "" {
		b.WriteString("\r\n👤 @" + html.EscapeString(ticket.TgUsername))
	}
	b.WriteString("\r\n\r\n")
	for _, m := range messages {
		who := "👤 " + html.EscapeString(m.Author)
		if m.FromAdmin {
			who = "🛡 " + t.botText("tgbot.messages.ticketSupport", "پشتیبانی")
			if strings.TrimSpace(m.Author) != "" {
				who += " (" + html.EscapeString(m.Author) + ")"
			}
		} else if strings.TrimSpace(m.Author) == "" {
			who = "👤 " + t.botText("tgbot.messages.ticketCustomer", "کاربر")
		}
		b.WriteString(who + ":\r\n" + html.EscapeString(m.Body) + "\r\n\r\n")
	}
	idStr := strconv.Itoa(ticket.Id)
	rows := [][]telego.InlineKeyboardButton{}
	if ticket.Status != model.TicketStatusClosed {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.supportReply", "✍️ پاسخ", supportRpPfx+idStr)))
	}
	if isAdmin {
		if ticket.Status == model.TicketStatusClosed {
			rows = append(rows, tu.InlineKeyboardRow(
				t.btnLabel("tgbot.buttons.supportReopen", "🔓 بازگشایی تیکت", supportRopPfx+idStr)))
		} else {
			rows = append(rows, tu.InlineKeyboardRow(
				t.btnLabel("tgbot.buttons.supportClose", "🔒 بستن تیکت", supportClsPfx+idStr)))
		}
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbSupport)))
	} else {
		rows = append(rows, tu.InlineKeyboardRow(
			t.btnLabel("tgbot.buttons.supportMy", "📂 تیکت\u200cهای من", cbSupportMy)))
	}
	if callbackID != "" {
		t.answerSilent(callbackID)
	}
	t.renderScreen(chatID, t.newScreen("main", strings.TrimRight(b.String(), "\r\n"), rows...))
}

// askSupportReply sets the reply state for the customer or the admin and shows
// the prompt screen.
func (t *Tgbot) askSupportReply(chatID int64, actor chatUser, ticketID int, isAdmin bool, callbackID string) {
	support := service.SupportService{}
	ticket, err := support.GetTicket(ticketID)
	if err != nil {
		t.sendCallbackAnswerTgBot(callbackID, t.botText("tgbot.messages.ticketNotFound", "تیکت پیدا نشد."))
		return
	}
	if !isAdmin && ticket.TgUserID != actor.userID {
		t.sendCallbackAnswerTgBot(callbackID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	if ticket.Status == model.TicketStatusClosed {
		t.sendCallbackAnswerTgBot(callbackID, t.botText("tgbot.messages.ticketIsClosed", "این تیکت بسته شده است."))
		return
	}
	state := supportUserRpState + strconv.Itoa(ticketID)
	if isAdmin {
		state = supportAdmRpState + strconv.Itoa(ticketID)
	}
	userStateMgr.set(actor, state)
	t.answerSilent(callbackID)
	prompt := t.botText("tgbot.messages.supportAskReply", "✍️ متن پاسخ خود را ارسال کنید:")
	t.renderScreen(chatID, t.newScreen("main", prompt,
		tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", supportOpenPfx+strconv.Itoa(ticketID)))))
}

// notifyAdminsSupportTicket posts a new ticket (or a customer's follow-up) to
// the admins with an open button.
func (t *Tgbot) notifyAdminsSupportTicket(ticket *model.SupportTicket, body string, isNew bool) {
	idStr := strconv.Itoa(ticket.Id)
	title := "🎫 پیام جدید در تیکت پشتیبانی"
	if isNew {
		title = "🎫 تیکت پشتیبانی جدید"
	}
	text := fmt.Sprintf("%s #%d\r\nبخش: %s\r\nکاربر: %s (%s)\r\n\r\n%s",
		title, ticket.Id, supportDeptLabel(t, ticket.Department),
		html.EscapeString(ticket.TgUsername), strconv.FormatInt(ticket.TgUserID, 10),
		html.EscapeString(truncateRunes(body, 800)))
	markup := tu.InlineKeyboard(tu.InlineKeyboardRow(
		t.btnLabel("tgbot.buttons.supportOpen", "📂 مشاهده و پاسخ", supportOpenPfx+idStr)))
	t.SendMsgToTgbotAdmins(text, markup)
}

// handleExtrasInput consumes text messages that belong to the extra flows. It
// returns true when the message was handled.
func (t *Tgbot) handleExtrasInput(message *telego.Message, actor chatUser, state string) bool {
	switch {
	case strings.HasPrefix(state, supportNewStatePfx):
		t.saveNewSupportTicket(message, actor, strings.TrimPrefix(state, supportNewStatePfx))
		return true
	case strings.HasPrefix(state, supportUserRpState):
		t.saveSupportReply(message, actor, strings.TrimPrefix(state, supportUserRpState), false)
		return true
	case strings.HasPrefix(state, supportAdmRpState):
		if !checkAdmin(actor.userID) {
			userStateMgr.clear(actor)
			return true
		}
		t.saveSupportReply(message, actor, strings.TrimPrefix(state, supportAdmRpState), true)
		return true
	}
	return false
}

func (t *Tgbot) saveNewSupportTicket(message *telego.Message, actor chatUser, department string) {
	body := strings.TrimSpace(message.Text)
	if body == "" {
		t.sendNotice(actor.chatID, t.botText("tgbot.messages.supportEmptyMessage", "پیام نمی\u200cتواند خالی باشد."))
		return
	}
	username := ""
	if message.From != nil {
		username = message.From.Username
		if username == "" {
			username = userDisplayName(message.From)
		}
	}
	support := service.SupportService{}
	ticket, err := support.CreateTicket(actor.userID, username, department, body)
	if err != nil {
		userStateMgr.clear(actor)
		switch {
		case errors.Is(err, service.ErrSupportInvalidDept):
			t.sendNotice(actor.chatID, t.botText("tgbot.messages.supportInvalidDept", "بخش انتخابی معتبر نیست."))
		case errors.Is(err, service.ErrSupportMessageTooLong):
			t.sendNotice(actor.chatID, t.botText("tgbot.messages.supportMessageTooLong", "پیام بیش از حد طولانی است."))
		default:
			t.sendNotice(actor.chatID, t.I18nBot("tgbot.answers.errorOperation"))
		}
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	t.notifyAdminsSupportTicket(ticket, body, true)
	t.sendNotice(actor.chatID, t.botTextParams("tgbot.messages.supportCreated",
		fmt.Sprintf("✅ تیکت #%d ثبت شد. پاسخ پشتیبانی در همین چت ارسال می\u200cشود.", ticket.Id),
		"Id=="+strconv.Itoa(ticket.Id)))
	t.screenSupportTicket(actor.chatID, actor, ticket.Id, checkAdmin(actor.userID), "")
}

func (t *Tgbot) saveSupportReply(message *telego.Message, actor chatUser, idRaw string, fromAdmin bool) {
	ticketID, err := strconv.Atoi(strings.TrimSpace(idRaw))
	if err != nil {
		userStateMgr.clear(actor)
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	body := strings.TrimSpace(message.Text)
	if body == "" {
		t.sendNotice(actor.chatID, t.botText("tgbot.messages.supportEmptyMessage", "پیام نمی\u200cتواند خالی باشد."))
		return
	}
	support := service.SupportService{}
	ticket, err := support.GetTicket(ticketID)
	if err != nil || (!fromAdmin && ticket.TgUserID != actor.userID) {
		userStateMgr.clear(actor)
		t.sendNotice(actor.chatID, t.botText("tgbot.messages.ticketNotFound", "تیکت پیدا نشد."))
		return
	}
	author := ""
	if fromAdmin {
		author = "پشتیبانی"
	} else if message.From != nil {
		author = message.From.Username
		if author == "" {
			author = userDisplayName(message.From)
		}
	}
	updated, _, err := support.AddTicketMessage(ticketID, fromAdmin, author, body)
	if err != nil {
		if errors.Is(err, service.ErrSupportTicketClosed) {
			userStateMgr.clear(actor)
			t.sendNotice(actor.chatID, t.botText("tgbot.messages.ticketIsClosed", "این تیکت بسته شده است."))
			return
		}
		if errors.Is(err, service.ErrSupportMessageTooLong) {
			t.sendNotice(actor.chatID, t.botText("tgbot.messages.supportMessageTooLong", "پیام بیش از حد طولانی است."))
			return
		}
		t.sendNotice(actor.chatID, t.I18nBot("tgbot.answers.errorOperation"))
		return
	}
	userStateMgr.clear(actor)
	t.deleteIncoming(message)
	if !fromAdmin {
		t.notifyAdminsSupportTicket(updated, body, false)
	}
	t.screenSupportTicket(actor.chatID, actor, ticketID, fromAdmin, "")
}

// handleExtrasCallback owns the callback tokens of terms, add-existing and
// support. It returns true when the callback was consumed.
func (t *Tgbot) handleExtrasCallback(chatID int64, actor chatUser, callbackQuery *telego.CallbackQuery, isAdmin bool) bool {
	data := callbackQuery.Data
	switch {
	case data == cbSupport:
		t.answerSilent(callbackQuery.ID)
		if isAdmin {
			t.screenSupportAdmin(chatID)
		} else {
			t.screenSupport(chatID, actor.userID)
		}
		return true
	case data == cbSupportNew:
		t.answerSilent(callbackQuery.ID)
		t.screenSupportDepartments(chatID)
		return true
	case data == cbSupportMy:
		t.answerSilent(callbackQuery.ID)
		t.screenMySupportTickets(chatID, actor.userID)
		return true
	case strings.HasPrefix(data, supportDeptPfx):
		dept := strings.TrimSpace(strings.TrimPrefix(data, supportDeptPfx))
		if !service.ValidTicketDepartment(dept) {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.answerSilent(callbackQuery.ID)
		userStateMgr.set(actor, supportNewStatePfx+dept)
		prompt := t.botText("tgbot.messages.supportAskMessage",
			"✍️ پیام خود را بنویسید؛ تیم پشتیبانی در همین چت پاسخ می\u200cدهد.")
		t.renderScreen(chatID, t.newScreen("main", prompt,
			tu.InlineKeyboardRow(t.btnLabel("tgbot.buttons.back", "↩️ بازگشت", cbSupport))))
		return true
	case strings.HasPrefix(data, supportOpenPfx):
		ticketID, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(data, supportOpenPfx)))
		if err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.screenSupportTicket(chatID, actor, ticketID, isAdmin, callbackQuery.ID)
		return true
	case strings.HasPrefix(data, supportRpPfx):
		ticketID, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(data, supportRpPfx)))
		if err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		t.askSupportReply(chatID, actor, ticketID, isAdmin, callbackQuery.ID)
		return true
	case strings.HasPrefix(data, supportClsPfx), strings.HasPrefix(data, supportRopPfx):
		if !isAdmin {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		closing := strings.HasPrefix(data, supportClsPfx)
		raw := strings.TrimPrefix(data, supportClsPfx)
		if !closing {
			raw = strings.TrimPrefix(data, supportRopPfx)
		}
		ticketID, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.I18nBot("tgbot.answers.errorOperation"))
			return true
		}
		status := model.TicketStatusOpen
		if closing {
			status = model.TicketStatusClosed
		}
		support := service.SupportService{}
		if err := support.SetTicketStatus(ticketID, status); err != nil {
			t.sendCallbackAnswerTgBot(callbackQuery.ID, t.botText("tgbot.messages.ticketNotFound", "تیکت پیدا نشد."))
			return true
		}
		t.answerSilent(callbackQuery.ID)
		t.screenSupportTicket(chatID, actor, ticketID, isAdmin, "")
		return true
	}
	return t.handleUsagePaygCallback(chatID, actor, callbackQuery, isAdmin)
}





