package main

import (
	"flag"
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/zalando/go-keyring"

	"github.com/effect-digital/snapshooter-tui/internal/tui"
)

// Set by GoReleaser at build time.
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.BoolVar(showVersion, "v", false, "shorthand for --version")
	allowRemote := flag.Bool("allow-remote", false, "allow restoring to a MySQL host other than this machine")
	flag.BoolVar(allowRemote, "r", false, "shorthand for --allow-remote")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}

	token := os.Getenv("SNAPSHOOTER_TOKEN")
	if token == "" {
		token, _ = keyring.Get(tui.KeyringService, tui.KeyringUser)
	}
	model := tui.New(tui.Options{Version: version, Token: token, AllowRemote: *allowRemote})
	if _, err := tea.NewProgram(model, tea.WithAltScreen()).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
