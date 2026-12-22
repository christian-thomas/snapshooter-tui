# snaptui

A terminal UI for [SnapShooter](https://snapshooter.com) backups. Run a backup, restore one
to your own machine, or check the health of every job, without opening the web app.

This is an unofficial tool and is not affiliated with SnapShooter or DigitalOcean.

## Install

With Homebrew on macOS or Linux:

```sh
brew tap effect-digital/snapshooter-tui https://github.com/effect-digital/snapshooter-tui
brew trust effect-digital/snapshooter-tui
brew install --cask snaptui
```

Recent Homebrew versions refuse casks from a tap until you trust it. If your Homebrew has
no `brew trust` command, leave that line out.

Or download the archive for your machine from the
[releases page](https://github.com/effect-digital/snapshooter-tui/releases), unpack it and
move `snaptui` somewhere on your `PATH`.

snaptui checks for a newer release when it starts. Choose Update in the menu or press
`ctrl+u` to install it, or run
`brew update && brew upgrade --cask snaptui` if you installed with Homebrew.

## Get started

```sh
snaptui
```

On first run it asks for an API token, which you create at
<https://app.snapshooter.com/settings/api>. The token is stored in your system keychain.
Set `SNAPSHOOTER_TOKEN` to supply it from the environment.

A SnapShooter token has full access to your account, so treat it like a password.

## What it does

- **Back up**: pick a job and run it now. Choose "Back up" to wait for it to finish, or
  "Back up and restore" to restore the new backup to this machine afterwards. Press `r` on
  a finished backup to restore it after all.
- **Restore**: pick a job, a backup and a database file, then download the dump and import
  it into a local MySQL or a Docker container. After a successful restore, "Same as last
  time" reuses that database and connection for the same job and file. "Download only"
  saves the dump to `~/Downloads` without importing it.
- **Job health**: every job's latest backup, with failed and overdue jobs first. A job is
  overdue when it has missed two scheduled runs.

Every list filters as you type. Several words narrow the list together, so `monthly 12-01`
finds the monthly backup from 1st December.

| Key | Action |
|---|---|
| type | filter the list |
| ↑ ↓ | move |
| enter | select |
| esc | clear the filter, or go back |
| 1 to 4 | pick that item on the main menu |
| ctrl+u | install a newer release when one is offered |
| ctrl+c | quit, or cancel a running restore |

## Restore targets

- **Local MySQL**: uses the `mysql` client on your `PATH`.
- **Docker container**: runs `mysql` inside a running container with `docker exec`.

If the target database exists, snaptui asks you to type its name, then drops and recreates
it. It refuses a MySQL host other than this machine unless you start it with
`--allow-remote` (or `-r`). Database passwords are never saved.

## Limits

- MySQL dumps (`.sql.gz`) only.
- Encrypted backups are listed but cannot be restored yet.
