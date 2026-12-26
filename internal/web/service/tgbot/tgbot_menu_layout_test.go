package tgbot

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// seedFullMainMenu enables every optional menu action so the complete layout can be checked.
func seedFullMainMenu(t *testing.T) {
	t.Helper()
	seedTrialShop(t)

	svc := &service.ShopService{}
	cfg, err := svc.GetConfig()
	if err != nil {
		t.Fatalf("get config: %v", err)
	}
	settings := cfg.ShopSettings
	settings.ReferralEnable = true
	settings.ReferralMode = service.ShopReferralPercent
	settings.ReferralPercent = 10
	settings.ReferralNewUserCredit = 5_000
	if err := svc.SaveSettings(settings); err != nil {
		t.Fatalf("save referral settings: %v", err)
	}
}

func menuLabels(t *testing.T, tb *Tgbot, level userLevel) map[string]string {
	t.Helper()
	labels := make(map[string]string)
	for _, item := range tb.menuItems(level) {
		labels[item.action] = tb.menuLabel(item.key, item.label)
	}
	return labels
}

func TestMainMenuKeyboardUsesTwoColumnGridForClients(t *testing.T) {
	localizeWithRealBundle(t)
	seedFullMainMenu(t)
	tb, _ := newScreenTgbot(t, false)

	kb := tb.mainMenuKeyboard(levelClient)
	if kb == nil {
		t.Fatal("mainMenuKeyboard returned nil")
	}
	if !kb.ResizeKeyboard || !kb.IsPersistent {
		t.Fatalf("reply keyboard options = resize:%v persistent:%v, want both true", kb.ResizeKeyboard, kb.IsPersistent)
	}

	labels := menuLabels(t, tb, levelClient)
	if len(labels) != 6 {
		t.Fatalf("client menu actions = %d, want 6: %v", len(labels), labels)
	}
	adminLabel := tb.menuLabel("tgbot.menu.adminPanel", "⚙️ پنل مدیریت")
	pairs := [][]string{
		{menuShop, menuTrial},
		{menuAccount, menuGuide},
		{menuReferral, menuSupport},
	}
	if len(kb.Keyboard) != len(pairs) {
		t.Fatalf("client keyboard rows = %d, want %d: %+v", len(kb.Keyboard), len(pairs), kb.Keyboard)
	}
	for i, pair := range pairs {
		row := kb.Keyboard[i]
		if len(row) != len(pair) {
			t.Fatalf("row %d has %d buttons, want %d: %+v", i, len(row), len(pair), row)
		}
		for j, action := range pair {
			if row[j].Text != labels[action] {
				t.Errorf("row %d button %d = %q, want %q (%s)", i, j, row[j].Text, labels[action], action)
			}
		}
	}
	for _, row := range kb.Keyboard {
		for _, button := range row {
			if button.Text == adminLabel {
				t.Fatalf("client keyboard contains the admin panel button: %+v", kb.Keyboard)
			}
		}
	}

	for _, item := range tb.clientMenuItems() {
		label := tb.menuLabel(item.key, item.label)
		if label == adminLabel {
			t.Fatalf("client menu items contain the admin panel item: %+v", tb.clientMenuItems())
		}
		if action, ok := tb.replyMenuAction(label, levelClient); !ok || action != item.action {
			t.Errorf("replyMenuAction(%q, client) = (%q, %v), want (%q, true)", label, action, ok, item.action)
		}
	}
}

func TestMainMenuKeyboardKeepsAdminPanelOnSeparateRowForAdminsOnly(t *testing.T) {
	localizeWithRealBundle(t)
	seedFullMainMenu(t)
	withAdmins(t, 1)
	tb, _ := newScreenTgbot(t, false)

	if got := tb.levelOf(1); got != levelAdmin {
		t.Fatalf("levelOf(admin) = %v, want levelAdmin", got)
	}
	if got := tb.levelOf(9999); got == levelAdmin {
		t.Fatal("ordinary user is classified as admin")
	}

	clientKB := tb.mainMenuKeyboard(levelClient)
	adminKB := tb.mainMenuKeyboard(levelAdmin)
	if got, want := len(adminKB.Keyboard), len(clientKB.Keyboard)+1; got != want {
		t.Fatalf("admin keyboard rows = %d, want %d: %+v", got, want, adminKB.Keyboard)
	}
	for i, row := range clientKB.Keyboard {
		if len(adminKB.Keyboard[i]) != len(row) {
			t.Fatalf("admin row %d has %d buttons, want %d", i, len(adminKB.Keyboard[i]), len(row))
		}
		for j, button := range row {
			if adminKB.Keyboard[i][j].Text != button.Text {
				t.Errorf("admin row %d button %d = %q, want %q", i, j, adminKB.Keyboard[i][j].Text, button.Text)
			}
		}
	}
	adminRow := adminKB.Keyboard[len(adminKB.Keyboard)-1]
	adminLabel := tb.menuLabel("tgbot.menu.adminPanel", "⚙️ پنل مدیریت")
	if len(adminRow) != 1 || adminRow[0].Text != adminLabel {
		t.Fatalf("admin final row = %+v, want single %q button", adminRow, adminLabel)
	}
	if action, ok := tb.replyMenuAction(adminLabel, levelAdmin); !ok || action != menuAdminPanel {
		t.Errorf("replyMenuAction(admin label, admin) = (%q, %v), want (%q, true)", action, ok, menuAdminPanel)
	}
	if _, ok := tb.replyMenuAction(adminLabel, levelClient); ok {
		t.Fatal("client menu routes the admin panel label")
	}

	labels := menuLabels(t, tb, levelAdmin)
	for _, action := range []string{menuShop, menuTrial, menuAccount, menuGuide, menuReferral, menuSupport, menuAdminPanel} {
		if label := labels[action]; label == "" {
			t.Fatalf("admin menu is missing %s", action)
		}
	}
}

func TestMainMenuKeyboardOmitsUnavailableOptionalButtons(t *testing.T) {
	localizeWithRealBundle(t)
	seedWalletShop(t)
	tb, _ := newScreenTgbot(t, false)

	kb := tb.mainMenuKeyboard(levelClient)
	labels := menuLabels(t, tb, levelClient)
	if len(kb.Keyboard) != 3 {
		t.Fatalf("client keyboard rows without optional actions = %d, want 3: %+v", len(kb.Keyboard), kb.Keyboard)
	}
	if row := kb.Keyboard[0]; len(row) != 1 || row[0].Text != labels[menuShop] {
		t.Fatalf("first row = %+v, want only the shop button", kb.Keyboard[0])
	}
	if row := kb.Keyboard[1]; len(row) != 2 || row[0].Text != labels[menuAccount] || row[1].Text != labels[menuGuide] {
		t.Fatalf("second row = %+v, want account and guide", kb.Keyboard[1])
	}
	if row := kb.Keyboard[2]; len(row) != 1 || row[0].Text != labels[menuSupport] {
		t.Fatalf("third row = %+v, want only support", kb.Keyboard[2])
	}
}
