# snaptui

A terminal UI for [SnapShooter](https://snapshooter.com) backups. The menu offers three
things:

- **Back up**: pick a job and run it now. Choose "Back up" to wait for it to finish, or
  "Back up and restore" to restore the new backup to this machine afterwards. Press `r` on
  a finished backup to restore it after all.
- **Restore**: pick a job, a backup and a database file, then download the dump and import
  it into a local MySQL or a Docker container. After a successful restore, "Same as last
  time" reuses that database and connection for the same job and file. "Download only"
  saves the dump to `~/Downloads` without importing it.
- **Job health**: every job's latest backup, with failed and overdue jobs first. A job is
  overdue when it has missed two scheduled runs.

This is an unofficial tool and is not affiliated with SnapShooter or DigitalOcean.

## Install

Download the archive for your machine from the releases page, or with the GitHub CLI on an
Apple silicon Mac:

```sh
gh release download --repo christian-thomas/snapshooter-tui --pattern '*darwin_arm64.tar.gz' --output - | tar -xz snaptui
mv snaptui /usr/local/bin/
```

snaptui checks for a newer release on start and installs it when you press `ctrl+u`.

## Use

```sh
snaptui
```

On first run it asks for an API token, which you create at
`app.snapshooter.com/settings/api`. The token is stored in your system keychain. Set
`SNAPSHOOTER_TOKEN` to supply it from the environment.

Every list filters as you type. Several words narrow the list together, so `monthly 12-01`
finds the monthly backup from 1st December.

| Key | Action |
|---|---|
| type | filter the list |
| ↑ ↓ | move |
| enter | select |
| esc | clear the filter, or go back |
| ctrl+u | install a newer release when one is offered |
| ctrl+c | quit, or cancel a running restore |

## Restore targets

- **Local MySQL**: uses the `mysql` client on your `PATH`.
- **Docker container**: runs `mysql` inside a running container with `docker exec`.

If the target database exists, snaptui asks you to type its name, then drops and recreates
it. It refuses a MySQL host other than this machine unless you start it with
`--allow-remote`.

## Limits

- MySQL dumps (`.sql.gz`) only.
- Encrypted backups are listed but cannot be restored yet.
- The update check needs `GITHUB_TOKEN` or a logged-in `gh` while the repository is private.

## Develop

```sh
go test ./...
go run .
goreleaser release --snapshot --clean
```
