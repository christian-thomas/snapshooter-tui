package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/christian-thomas/snapshooter-tui/internal/api"
)

func press(test *testing.T, model Model, keys ...string) Model {
	for _, key := range keys {
		message := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
		switch key {
		case "enter":
			message = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			message = tea.KeyMsg{Type: tea.KeyEsc}
		}
		updated, _ := model.Update(message)
		model = updated.(Model)
	}
	return model
}

func send(model Model, message tea.Msg) Model {
	updated, _ := model.Update(message)
	return updated.(Model)
}

func TestFlowFromJobToConfirmation(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	model := New(Options{Version: "dev", Token: "token"})
	model = send(model, jobsMsg{[]api.Job{{ID: "one", Name: "Alpha production"}, {ID: "two", Name: "Beta staging"}}})

	model = press(test, model, "b", "t", "s")
	if view := model.View(); !strings.Contains(view, "Beta staging") || strings.Contains(view, "Alpha production") {
		test.Fatalf("typing should narrow the job list:\n%s", view)
	}
	model = press(test, model, "enter")
	if model.job.ID != "two" || model.loading == "" {
		test.Fatalf("enter should pick the filtered job, got %+v", model.job)
	}

	model = send(model, backupsMsg{[]api.Backup{
		{ID: "locked", CreatedAt: "2026-12-22T00:01:31.000000Z", EncryptionKey: "abc"},
		{ID: "open", CreatedAt: "2026-12-21T00:00:16.000000Z", Files: []api.File{{Name: "path/to/shop-live.sql.gz", Size: "744 bytes"}}},
	}})
	if model = press(test, model, "enter"); model.screen != screenBackups {
		test.Fatalf("an encrypted backup must not be selectable")
	}
	model = press(test, model, "1", "2", "-", "2", "1", "enter", "enter", "enter")
	if model.screen != screenForm || model.file.Name != "path/to/shop-live.sql.gz" {
		test.Fatalf("expected the connection form, got screen %d", model.screen)
	}
	if database := model.inputs[len(model.inputs)-1].Value(); database != "shop_live" {
		test.Errorf("default database name: %q", database)
	}

	model.inputs[0].SetValue("db.example.com")
	model = press(test, model, "enter")
	if model.screen != screenForm || model.err == nil {
		test.Fatalf("a remote host must be refused without --allow-remote")
	}

	model = press(test, model, "esc")
	model.screen, model.exists = screenConfirm, true
	model.target.Database = "shop_live"
	model = send(model, existsMsg{exists: true})
	model = press(test, model, "w", "r", "o", "n", "g", "enter")
	if model.screen != screenConfirm || model.err == nil {
		test.Fatalf("overwriting needs the database name typed in full")
	}
}

func TestTokenScreenLinksToTheTokenPage(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	view := New(Options{Version: "dev"}).View()
	if !strings.Contains(view, "\x1b]8;;https://app.snapshooter.com/settings/api") {
		test.Errorf("token page is not a terminal hyperlink:\n%q", view)
	}
}
