// Package tui is the terminal interface: pick a job, a backup and a file, then restore it.
package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/progress"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/creativeprojects/go-selfupdate"
	"github.com/zalando/go-keyring"

	"github.com/christian-thomas/snapshooter-tui/internal/api"
	"github.com/christian-thomas/snapshooter-tui/internal/restore"
	"github.com/christian-thomas/snapshooter-tui/internal/update"
)

const (
	KeyringService = "snaptui"
	KeyringUser    = "api-token"
	tokenURL       = "https://app.snapshooter.com/settings/api"
)

// The full URL stays visible so terminals without hyperlink support can still detect it.
func link(address string) string {
	return ansi.SetHyperlink(address) + underline.Render(address) + ansi.ResetHyperlink()
}

type screen int

const (
	screenToken screen = iota
	screenJobs
	screenBackups
	screenFiles
	screenKind
	screenContainer
	screenForm
	screenConfirm
	screenRunning
	screenDone
)

var previous = map[screen]screen{
	screenBackups:   screenJobs,
	screenFiles:     screenBackups,
	screenKind:      screenFiles,
	screenContainer: screenKind,
	screenConfirm:   screenForm,
}

var unsafeNameCharacters = regexp.MustCompile(`[^A-Za-z0-9_]`)

type Options struct {
	Version     string
	Token       string
	AllowRemote bool
}

type (
	jobsMsg       struct{ jobs []api.Job }
	backupsMsg    struct{ backups []api.Backup }
	containersMsg struct{ containers []restore.Container }
	existsMsg     struct{ exists bool }
	doneMsg       struct{ err error }
	failedMsg     struct{ err error }
	releaseMsg    struct{ release *selfupdate.Release }
	updatedMsg    struct{ err error }
	tickMsg       struct{}
)

type Model struct {
	options Options
	client  *api.Client
	screen  screen
	pickers map[screen]picker
	loading string
	err     error
	height  int

	jobs       []api.Job
	backups    []api.Backup
	containers []restore.Container
	job        api.Job
	backup     api.Backup
	file       api.File
	target     restore.Target

	labels   []string
	inputs   []textinput.Model
	focus    int
	exists   bool
	confirm  textinput.Model
	token    textinput.Model
	progress *restore.Progress
	bar      progress.Model
	cancel   context.CancelFunc
	quitting bool
	started  time.Time

	release    *selfupdate.Release
	updateNote string
}

func New(options Options) Model {
	token := textinput.New()
	token.Prompt = "API token: "
	token.EchoMode = textinput.EchoPassword
	token.Focus()
	model := Model{
		options: options,
		pickers: map[screen]picker{},
		token:   token,
		target:  loadTarget(),
		bar:     progress.New(progress.WithDefaultGradient()),
		height:  24,
		screen:  screenToken,
	}
	if options.Token != "" {
		model.client = api.New(options.Token)
		model.screen = screenJobs
		model.loading = "Loading backup jobs"
	}
	return model
}

func (model Model) Init() tea.Cmd {
	commands := []tea.Cmd{textinput.Blink, checkRelease(model.options.Version)}
	if model.client != nil {
		commands = append(commands, loadJobs(model.client))
	}
	return tea.Batch(commands...)
}

func checkRelease(version string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		// A failed check must never get in the way of a restore.
		release, _ := update.Check(ctx, version)
		return releaseMsg{release}
	}
}

func loadJobs(client *api.Client) tea.Cmd {
	return func() tea.Msg {
		jobs, err := client.Jobs(context.Background())
		if err != nil {
			return failedMsg{err}
		}
		return jobsMsg{jobs}
	}
}

func tick() tea.Cmd {
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return tickMsg{} })
}

func configPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "snaptui", "config.json")
}

func loadTarget() restore.Target {
	target := restore.Target{Host: "127.0.0.1", Port: "3306", User: "root"}
	if content, err := os.ReadFile(configPath()); err == nil {
		_ = json.Unmarshal(content, &target)
	}
	return target
}

// The password and database name are tagged out of the JSON, so only connection details persist.
func saveTarget(target restore.Target) {
	content, err := json.MarshalIndent(target, "", "  ")
	if err != nil || configPath() == "" {
		return
	}
	if os.MkdirAll(filepath.Dir(configPath()), 0o700) == nil {
		_ = os.WriteFile(configPath(), content, 0o600)
	}
}

func (model Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		model.height = msg.Height
		model.bar.Width = min(msg.Width-4, 60)
		return model, nil

	case tea.KeyMsg:
		return model.handleKey(msg)

	case failedMsg:
		model.loading = ""
		model.err = msg.err
		var apiError *api.Error
		if errors.As(msg.err, &apiError) && apiError.Status == 401 {
			model.err = errors.New("SnapShooter rejected that token")
			model.screen = screenToken
		}
		return model, nil

	case jobsMsg:
		model.loading = ""
		model.jobs = msg.jobs
		items := make([]pickItem, len(msg.jobs))
		for index, job := range msg.jobs {
			items[index] = pickItem{label: job.Name, detail: strings.TrimSpace(job.Recipe + "  last ran " + shortTime(job.LastRanAt))}
		}
		model.pickers[screenJobs] = newPicker("Backup jobs", items)
		return model, nil

	case backupsMsg:
		model.loading = ""
		model.backups = msg.backups
		items := make([]pickItem, len(msg.backups))
		for index, backup := range msg.backups {
			item := pickItem{label: shortTime(backup.CreatedAt), detail: fmt.Sprintf("%s  %s  %d file(s)", backup.Tags, backup.Status, len(backup.Files))}
			if backup.EncryptionKey != "" {
				item.disabled = true
				item.detail += "  encrypted, not supported yet"
			}
			items[index] = item
		}
		model.pickers[screenBackups] = newPicker("Completed backups of "+model.job.Name, items)
		model.screen = screenBackups
		return model, nil

	case containersMsg:
		model.loading = ""
		model.containers = msg.containers
		items := make([]pickItem, len(msg.containers))
		for index, container := range msg.containers {
			items[index] = pickItem{label: container.Name, detail: container.Image}
		}
		model.pickers[screenContainer] = newPicker("Running containers", items)
		model.screen = screenContainer
		return model, nil

	case existsMsg:
		model.loading = ""
		model.exists = msg.exists
		model.confirm = textinput.New()
		model.confirm.Prompt = "Database name: "
		model.confirm.Focus()
		model.screen = screenConfirm
		return model, nil

	case doneMsg:
		if model.quitting {
			return model, tea.Quit
		}
		model.err = msg.err
		model.screen = screenDone
		return model, nil

	case tickMsg:
		if model.screen == screenRunning {
			return model, tick()
		}
		return model, nil

	case releaseMsg:
		model.release = msg.release
		return model, nil

	case updatedMsg:
		model.updateNote = fmt.Sprintf("Updated to %s. Restart snaptui to use it.", model.release.Version())
		if msg.err != nil {
			model.updateNote = "Update failed: " + msg.err.Error()
		}
		model.release = nil
		return model, nil
	}
	return model, nil
}

func (model Model) handleKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "ctrl+c":
		if model.screen == screenRunning {
			// Wait for the restore to stop so it removes its temp file.
			model.quitting = true
			model.cancel()
			return model, nil
		}
		return model, tea.Quit
	case "ctrl+u":
		if model.release != nil && model.screen != screenRunning {
			release := model.release
			model.updateNote = "Installing " + release.Version()
			return model, func() tea.Msg { return updatedMsg{update.Apply(context.Background(), release)} }
		}
		return model, nil
	}
	if model.loading != "" || model.screen == screenRunning {
		return model, nil
	}
	model.err = nil

	switch model.screen {
	case screenToken:
		return model.updateToken(key)
	case screenForm:
		return model.updateForm(key)
	case screenConfirm:
		return model.updateConfirm(key)
	case screenDone:
		if key.String() == "enter" {
			model.screen = screenJobs
		}
		return model, nil
	}
	return model.updatePicker(key)
}

func (model Model) updateToken(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	if key.String() != "enter" {
		var command tea.Cmd
		model.token, command = model.token.Update(key)
		return model, command
	}
	token := strings.TrimSpace(model.token.Value())
	if token == "" {
		return model, nil
	}
	if err := keyring.Set(KeyringService, KeyringUser, token); err != nil {
		model.updateNote = "Could not save the token to the keychain; set SNAPSHOOTER_TOKEN to skip this prompt."
	}
	model.token.SetValue("")
	model.client = api.New(token)
	model.screen = screenJobs
	model.loading = "Loading backup jobs"
	return model, loadJobs(model.client)
}

func (model Model) updatePicker(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	pick := model.pickers[model.screen]
	switch key.String() {
	case "esc":
		if pick.input.Value() != "" {
			pick.input.SetValue("")
			pick.filter()
			model.pickers[model.screen] = pick
		} else if back, found := previous[model.screen]; found {
			model.screen = back
		}
		return model, nil
	case "enter":
		index, selectable := pick.selectedIndex()
		if !selectable {
			return model, nil
		}
		return model.choose(index)
	}
	command := pick.update(key)
	model.pickers[model.screen] = pick
	return model, command
}

func (model Model) choose(index int) (tea.Model, tea.Cmd) {
	switch model.screen {
	case screenJobs:
		model.job = model.jobs[index]
		model.loading = "Loading backups"
		client, jobID := model.client, model.job.ID
		return model, func() tea.Msg {
			backups, err := client.Backups(context.Background(), jobID)
			if err != nil {
				return failedMsg{err}
			}
			return backupsMsg{backups}
		}

	case screenBackups:
		model.backup = model.backups[index]
		items := make([]pickItem, len(model.backup.Files))
		for fileIndex, file := range model.backup.Files {
			item := pickItem{label: path.Base(file.Name), detail: file.Size}
			if !strings.HasSuffix(file.Name, ".sql.gz") {
				item.disabled = true
				item.detail += "  not a gzipped SQL dump"
			}
			items[fileIndex] = item
		}
		model.pickers[screenFiles] = newPicker("Files in the backup from "+shortTime(model.backup.CreatedAt), items)
		model.screen = screenFiles

	case screenFiles:
		model.file = model.backup.Files[index]
		model.pickers[screenKind] = newPicker("Restore "+path.Base(model.file.Name)+" to", []pickItem{
			{label: "Local MySQL", detail: "the mysql client on this machine"},
			{label: "Docker container", detail: "docker exec into a running container"},
		})
		model.screen = screenKind

	case screenKind:
		model.target.Docker = index == 1
		if !model.target.Docker {
			return model.showForm(), textinput.Blink
		}
		model.loading = "Listing containers"
		return model, func() tea.Msg {
			containers, err := restore.Containers(context.Background())
			if err != nil {
				return failedMsg{fmt.Errorf("docker: %w", err)}
			}
			return containersMsg{containers}
		}

	case screenContainer:
		model.target.Container = model.containers[index].Name
		return model.showForm(), textinput.Blink
	}
	return model, nil
}

func (model Model) showForm() Model {
	database := unsafeNameCharacters.ReplaceAllString(strings.TrimSuffix(path.Base(model.file.Name), ".sql.gz"), "_")
	model.labels = []string{"Host", "Port", "User", "Password", "Database"}
	values := []string{model.target.Host, model.target.Port, model.target.User, "", database}
	if model.target.Docker {
		model.labels, values = model.labels[2:], values[2:]
	}
	model.inputs = make([]textinput.Model, len(model.labels))
	for index, label := range model.labels {
		input := textinput.New()
		input.Prompt = fmt.Sprintf("%-10s", label+":")
		input.SetValue(values[index])
		if label == "Password" {
			input.EchoMode = textinput.EchoPassword
		}
		model.inputs[index] = input
	}
	model.focus = len(model.inputs) - 1
	model.inputs[model.focus].Focus()
	model.screen = screenForm
	return model
}

func (model Model) updateForm(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	move := 0
	switch key.String() {
	case "esc":
		model.screen = screenKind
		return model, nil
	case "tab", "down":
		move = 1
	case "shift+tab", "up":
		move = -1
	case "enter":
		return model.submitForm()
	}
	if move == 0 {
		var command tea.Cmd
		model.inputs[model.focus], command = model.inputs[model.focus].Update(key)
		return model, command
	}
	model.inputs[model.focus].Blur()
	model.focus = (model.focus + move + len(model.inputs)) % len(model.inputs)
	model.inputs[model.focus].Focus()
	return model, textinput.Blink
}

func (model Model) submitForm() (tea.Model, tea.Cmd) {
	for index, label := range model.labels {
		value := model.inputs[index].Value()
		switch label {
		case "Host":
			model.target.Host = strings.TrimSpace(value)
		case "Port":
			model.target.Port = strings.TrimSpace(value)
		case "User":
			model.target.User = strings.TrimSpace(value)
		case "Password":
			model.target.Password = value
		case "Database":
			model.target.Database = strings.TrimSpace(value)
		}
	}
	if err := model.target.Validate(model.options.AllowRemote); err != nil {
		model.err = err
		return model, nil
	}
	saveTarget(model.target)
	model.loading = "Checking the target database"
	target := model.target
	return model, func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		exists, err := target.Exists(ctx)
		if err != nil {
			return failedMsg{fmt.Errorf("could not reach MySQL: %w", err)}
		}
		return existsMsg{exists}
	}
}

func (model Model) updateConfirm(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "esc":
		model.screen = screenForm
		return model, nil
	case "enter":
		if model.exists && model.confirm.Value() != model.target.Database {
			model.err = errors.New("the name does not match")
			return model, nil
		}
		return model.startRestore()
	}
	var command tea.Cmd
	model.confirm, command = model.confirm.Update(key)
	return model, command
}

func (model Model) startRestore() (tea.Model, tea.Cmd) {
	ctx, cancel := context.WithCancel(context.Background())
	model.cancel = cancel
	model.progress = &restore.Progress{}
	model.started = time.Now()
	model.screen = screenRunning
	client, backupID, fileName := model.client, model.backup.ID, model.file.Name
	target, exists, restoreProgress := model.target, model.exists, model.progress
	run := func() tea.Msg {
		defer cancel()
		links, err := client.Download(ctx, backupID)
		if err != nil {
			return doneMsg{err}
		}
		link, found := links[fileName]
		if !found {
			link, found = links[path.Base(fileName)]
		}
		if !found {
			return doneMsg{fmt.Errorf("SnapShooter returned no download link for %s", path.Base(fileName))}
		}
		return doneMsg{restore.Run(ctx, link, target, exists, restoreProgress)}
	}
	return model, tea.Batch(run, tick())
}

func shortTime(timestamp string) string {
	parsed, err := time.Parse(time.RFC3339Nano, timestamp)
	if err != nil {
		if timestamp == "" {
			return "never"
		}
		return timestamp
	}
	return parsed.Format("2006-01-02 15:04")
}

func megabytes(size int64) string {
	return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
}

func (model Model) View() string {
	var body, help string
	switch {
	case model.loading != "":
		body, help = model.loading+"…", "ctrl+c quit"

	case model.screen == screenToken:
		body = bold.Render("Connect to SnapShooter") + "\n\nCreate a token at " + link(tokenURL) + " and paste it here.\nIt is stored in your system keychain.\n\n" + model.token.View()
		help = "enter save · ctrl+c quit"

	case model.screen == screenForm:
		lines := []string{bold.Render(model.targetTitle()), ""}
		for _, input := range model.inputs {
			lines = append(lines, input.View())
		}
		body, help = strings.Join(lines, "\n"), "tab next field · enter continue · esc back"

	case model.screen == screenConfirm:
		summary := fmt.Sprintf("Restore %s\nfrom %s, backup of %s\ninto database %s on %s", bold.Render(path.Base(model.file.Name)), model.job.Name, shortTime(model.backup.CreatedAt), bold.Render(model.target.Database), model.targetName())
		if model.exists {
			body = summary + fmt.Sprintf("\n\nThe database %s already exists. Restoring drops it and everything in it.\nType its name to confirm.\n\n%s", model.target.Database, model.confirm.View())
			help = "enter restore · esc back"
		} else {
			body, help = summary+"\n\nThe database does not exist yet and will be created.", "enter restore · esc back"
		}

	case model.screen == screenRunning:
		elapsed := time.Since(model.started).Round(time.Second)
		done, total := model.progress.Done.Load(), model.progress.Total.Load()
		switch {
		case model.quitting:
			body = "Stopping…"
		case model.progress.Importing.Load():
			body = fmt.Sprintf("Importing into %s… %s", model.target.Database, elapsed)
		case total > 0:
			body = fmt.Sprintf("Downloading %s of %s\n\n%s", megabytes(done), megabytes(total), model.bar.ViewAs(float64(done)/float64(total)))
		default:
			body = fmt.Sprintf("Downloading %s…", megabytes(done))
		}
		help = "ctrl+c cancel"

	case model.screen == screenDone:
		body = fmt.Sprintf("Restored %s into %s on %s in %s.", path.Base(model.file.Name), model.target.Database, model.targetName(), time.Since(model.started).Round(time.Second))
		if model.err != nil {
			body = "The restore did not finish."
		}
		help = "enter back to jobs · ctrl+c quit"

	default:
		body = model.pickers[model.screen].view(model.height - 10)
		help = "type to search · ↑↓ move · enter select · esc clear or back · ctrl+c quit"
	}

	footer := dim.Render(help)
	if model.err != nil {
		footer = "Error: " + model.err.Error() + "\n" + footer
	}
	if model.release != nil {
		footer += "\n" + fmt.Sprintf("Version %s is available. Press ctrl+u to install it.", model.release.Version())
	}
	if model.updateNote != "" {
		footer += "\n" + model.updateNote
	}
	return fmt.Sprintf("\n  %s\n\n%s\n\n%s\n", dim.Render("snaptui "+model.options.Version), indent(body), indent(footer))
}

func (model Model) targetName() string {
	if model.target.Docker {
		return "container " + model.target.Container
	}
	return model.target.Host
}

func (model Model) targetTitle() string {
	if model.target.Docker {
		return "MySQL in container " + model.target.Container
	}
	return "Local MySQL connection"
}

func indent(text string) string {
	return "  " + strings.ReplaceAll(text, "\n", "\n  ")
}
