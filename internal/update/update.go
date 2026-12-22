// Package update checks GitHub releases and replaces the running binary.
package update

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/creativeprojects/go-selfupdate"
)

const repository = "christian-thomas/snapshooter-tui"

func updater(ctx context.Context) (*selfupdate.Updater, error) {
	source, err := selfupdate.NewGitHubSource(selfupdate.GitHubConfig{APIToken: githubToken(ctx)})
	if err != nil {
		return nil, err
	}
	return selfupdate.NewUpdater(selfupdate.Config{
		Source:    source,
		Validator: &selfupdate.ChecksumValidator{UniqueFilename: "checksums.txt"},
	})
}

// A private repository needs a token to see releases; a public one works without.
func githubToken(ctx context.Context) string {
	if token := os.Getenv("GITHUB_TOKEN"); token != "" {
		return token
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "gh", "auth", "token").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(output))
}

// Check returns the newer release, or nil when the current version is the latest.
func Check(ctx context.Context, current string) (*selfupdate.Release, error) {
	if current == "dev" {
		return nil, nil
	}
	releases, err := updater(ctx)
	if err != nil {
		return nil, err
	}
	latest, found, err := releases.DetectLatest(ctx, selfupdate.ParseSlug(repository))
	if err != nil || !found || latest.LessOrEqual(current) {
		return nil, err
	}
	return latest, nil
}

func Apply(ctx context.Context, release *selfupdate.Release) error {
	releases, err := updater(ctx)
	if err != nil {
		return err
	}
	executable, err := selfupdate.ExecutablePath()
	if err != nil {
		return err
	}
	return releases.UpdateTo(ctx, release, executable)
}
