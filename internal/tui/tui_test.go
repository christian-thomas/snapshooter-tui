package tui

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/creativeprojects/go-selfupdate"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/effect-digital/snapshooter-tui/internal/api"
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
	if model = press(test, model, "r", "e", "s", "t", "o", "r", "e", "enter"); model.mode != modeRestore || model.screen != screenJobs {
		test.Fatalf("menu should open the restore flow, got mode %d screen %d", model.mode, model.screen)
	}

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

func TestBackupThenRestoreFlow(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	completed := api.Backup{ID: "new", Status: "completed", Files: []api.File{{Name: "path/shop.sql.gz"}}}
	for mode, expected := range map[int]screen{modeBackup: screenDone, modeBoth: screenFiles} {
		model := New(Options{Version: "dev", Token: "token"})
		model = send(model, jobsMsg{[]api.Job{{ID: "one", Name: "Alpha production"}}})
		if model = press(test, model, "enter", "enter"); model.screen != screenStartBackup || model.loading != "" {
			test.Fatalf("picking a job must ask before starting a backup, got screen %d", model.screen)
		}
		choice := []string{"enter"}
		if mode == modeBoth {
			choice = []string{"r", "e", "s", "t", "o", "r", "e", "enter"}
		}
		if model = press(test, model, choice...); model.mode != mode || model.loading == "" {
			test.Fatalf("expected mode %d and a starting backup, got mode %d", mode, model.mode)
		}
		model = send(model, startedMsg{"new"})
		model = send(model, statusMsg{api.Backup{ID: "new", Status: "running"}})
		if model.screen != screenBackingUp {
			test.Fatalf("a running backup should keep waiting, got screen %d", model.screen)
		}
		model = send(model, statusMsg{api.Backup{ID: "stale", Status: "completed"}})
		if model.screen != screenBackingUp {
			test.Fatalf("a status for another backup must be ignored")
		}
		if model = send(model, statusMsg{completed}); model.screen != expected || model.err != nil {
			test.Errorf("mode %d: screen %d, err %v", mode, model.screen, model.err)
		}
		if mode == modeBackup {
			if model = press(test, model, "r"); model.screen != screenFiles {
				test.Errorf("r on a finished backup should offer its files, got screen %d", model.screen)
			}
		}
	}

	model := New(Options{Version: "dev", Token: "token"})
	model.mode = modeBoth
	model = send(model, startedMsg{"new"})
	model = send(model, statusMsg{api.Backup{ID: "new", Status: "failed"}})
	if model.screen != screenDone || model.err == nil {
		test.Errorf("a failed backup must stop the flow with an error")
	}
}

func TestLostContactWhileBackingUpEndsTheWait(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	model := send(New(Options{Version: "dev", Token: "token"}), startedMsg{"new"})
	if model = send(model, failedMsg{errors.New("timeout")}); model.screen != screenDone || model.err == nil {
		test.Errorf("screen %d, err %v", model.screen, model.err)
	}
}

func TestBackingUpScreenLinksToTheBackupPage(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	view := send(New(Options{Version: "dev", Token: "token"}), startedMsg{"abc-123"}).View()
	if !strings.Contains(view, "\x1b]8;;https://app.snapshooter.com/backup/abc-123") {
		test.Errorf("no link to the backup page:\n%q", view)
	}
}

func TestSavedProfileAndDownloadOnly(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	model := New(Options{Version: "dev", Token: "token"})
	model.job = api.Job{ID: "job", Name: "Alpha production"}
	model.backup = api.Backup{ID: "backup", CreatedAt: "2026-12-21T00:00:16.000000Z", Files: []api.File{{Name: "path/shop.sql.gz"}}}
	model.file = model.backup.Files[0]
	model.target.Database, model.target.Password = "shop_local", "hunter2"
	model = send(model, doneMsg{})

	reopened := New(Options{Version: "dev", Token: "token"})
	saved, found := reopened.config.Profiles["job/shop.sql.gz"]
	if !found || saved.Database != "shop_local" || !saved.NeedsPassword || saved.Password != "" {
		test.Fatalf("profile not saved as expected: %+v", saved)
	}
	content, _ := os.ReadFile(configPath())
	if strings.Contains(string(content), "hunter2") {
		test.Fatalf("the password reached the config file")
	}

	reopened.job, reopened.backup, reopened.loading = model.job, model.backup, ""
	reopened = reopened.showFiles()
	reopened = press(test, reopened, "enter")
	if view := reopened.View(); !strings.Contains(view, "Same as last time") || !strings.Contains(view, "database shop_local on 127.0.0.1") {
		test.Fatalf("the saved profile should be offered first:\n%s", view)
	}
	form := press(test, reopened, "enter")
	if form.screen != screenForm || form.labels[form.focus] != "Password" || form.inputs[len(form.inputs)-1].Value() != "shop_local" {
		test.Errorf("a profile that needs a password should open the form on the password field")
	}

	download := press(test, reopened, "d", "o", "w", "n", "l", "o", "a", "d", "enter")
	if download.screen != screenRunning || !strings.HasSuffix(download.savePath, "/Downloads/shop-20261221-0000.sql.gz") {
		test.Errorf("download only: screen %d, path %q", download.screen, download.savePath)
	}
	download.cancel()
}

func TestMenuOffersUpdateWhenAReleaseIsAvailable(test *testing.T) {
	test.Setenv("HOME", test.TempDir())
	model := New(Options{Version: "dev", Token: "token"})
	model = send(model, jobsMsg{[]api.Job{{ID: "one", Name: "Alpha production"}}})
	if view := model.View(); strings.Contains(view, "Update") {
		test.Fatalf("menu should not offer an update without a release:\n%s", view)
	}
	if ignored := press(test, model, "4"); ignored.screen != screenMenu || ignored.updateNote != "" {
		test.Fatalf("pressing 4 with no update on offer should do nothing, got screen %d", ignored.screen)
	}
	model = send(model, releaseMsg{&selfupdate.Release{}, "0.1.5"})
	if view := model.View(); !strings.Contains(view, "install version 0.1.5") {
		test.Fatalf("menu should offer the update:\n%s", view)
	}
	if byNumber := press(test, model, "2"); byNumber.mode != modeRestore || byNumber.screen != screenJobs {
		test.Fatalf("pressing 2 should open the restore flow, got mode %d screen %d", byNumber.mode, byNumber.screen)
	}
	if byNumber := press(test, model, "4"); byNumber.updateNote != "Installing 0.1.5" {
		test.Fatalf("pressing 4 should start the install, got note %q", byNumber.updateNote)
	}
	updated, command := press(test, model, "u", "p", "d").Update(tea.KeyMsg{Type: tea.KeyEnter})
	if model = updated.(Model); command == nil || model.updateNote != "Installing 0.1.5" {
		test.Fatalf("choosing Update should start the install, got note %q", model.updateNote)
	}
	if model = send(model, updatedMsg{}); strings.Contains(model.View(), "install version") {
		test.Fatalf("menu should drop the Update item once installed:\n%s", model.View())
	}
}
