# Changelog

Every release of the DataDack CLI, newest first. The docs site shows this file,
so write it for the people who use the CLI. A release adds its section before
its tag: `## 1.2.0 - 2026-12-25`, a line that sums it up, then what is Added,
Changed or Fixed.

## 0.4.5 - 2026-12-31

Auto scaling groups can move to other subnets, and two zones are explained.

### Added

- `ddc autoscaling update-auto-scaling-group --subnet-ids` changes the subnets of a group. With subnets in two zones, the group moves one VM at a time until both zones have the same number.

### Changed

- The help of `ddc load-balancing create-load-balancer` says that subnets in two zones give a VM in each, sharing one address, at the same price.
- The help of `--capacity-rebalance` says that it has no effect: a group with subnets in several zones evens itself out.

## 0.4.4 - 2026-12-31

A new game gets a fair share of its server.

### Changed

- `ddc gameservers add-game-to-server` and `order-game-server` now give a game memory and disk that fit the size of the server. Before, every game got its minimum memory and 1 GB of disk. `--memory-mb` and `--disk-mb` still set your own limits.

### Fixed

- Minecraft now uses the memory it gets from `upgrade-game-server`.

## 0.4.3 - 2026-12-31

An upgrade gives a game server all of its new size.

### Changed

- `ddc gameservers upgrade-game-server` now also grows the disk to the size of the new plan, and the games on the server get the added memory and disk. A server whose disk is already bigger than the plan's can be upgraded too, and keeps its disk. The help says so.
- `ddc gameservers resize-game-server-disk` shares the added disk between the games on the server.

## 0.4.2 - 2026-12-31

Games start again by themselves after an upgrade.

### Changed

- After `ddc gameservers upgrade-game-server` and `resize-game-server-disk`, the games that were running now start again by themselves. The help of both commands says so.

## 0.4.1 - 2026-12-31

Suspended game servers can be switched back on.

### Added

- `ddc gameservers resume-game-server` starts a suspended game server again, with the games that were running.

### Fixed

- The help of `ddc gameservers suspend-game-server` says what a suspension does and what is still charged.

## 0.4.0 - 2026-12-30

The CLI now covers every DataDack service: 16 new services with 488 commands.

### Added

- **Compute and network:** `ddc autoscaling`, `ddc load-balancing`, `ddc vpn` and `ddc dedicated`.
- **Hosting:** `ddc gameservers` and `ddc hosting`. Deleting a paid game server or hosting account before its month is over needs `--force`. Nothing can be restored after that, and the money is not refunded.
- **Applications:** `ddc serverless` for functions, `ddc api-gateway`, `ddc managed-apps`, `ddc automations` and `ddc domains` for hostnames and certificates.
- **Management:** `ddc iam` for users, groups, roles, policies and keys, `ddc monitoring`, `ddc sso`, `ddc support` and `ddc integrations`.
- Load balancers, target groups, launch templates, auto scaling groups, VPN gateways and dedicated servers can be named by the number the console shows, such as `LB-4`.

### Changed

- `--all` reads lists to the end that say in the answer itself how to go on.
- Tables leave out a time that was never set.

### Fixed

- `--wait` follows resources that are read by their name, and keeps a password that is shown only once.
- `--wait` after deleting only a part of a resource no longer waits for the resource to disappear.
- The help of some JSON options showed notes meant for programmers.

Not available yet: lifecycle hooks of auto scaling groups, and custom domains and models of the API gateway.

## 0.3.6 - 2026-12-30

A monthly VM stays until its billing month ends, and an hourly VM can be terminated at any time.

### Added

- `ddc compute schedule-vm-deletion` has a VM terminated at the end of its billing month, before the next month is charged. `ddc compute cancel-vm-deletion` takes that back.

### Changed

- `--acknowledge-hourly-policy` is no longer needed. It is still accepted, and ignored.

### Fixed

- The help said that an hourly VM cannot be terminated before its billing month ends. That is the rule for monthly VMs.

## 0.3.5 - 2026-12-29

A security update. Please update with `ddc update`.

### Fixed

- The CLI is built with the newest Go, which has security fixes that earlier releases missed.

## 0.3.4 - 2026-12-29

Other programs, such as the coming Terraform provider, can use your sign-in.

### Added

- `ddc token` prints a short-lived token with its account and endpoint, for a program that acts as one of your profiles. The program never sees your key.

## 0.3.3 - 2026-12-29

A browser sign-in now lasts 24 hours, and `ddc login --key` asks for the key's ID and secret.

### Changed

- A browser sign-in ends 24 hours after you approve it, instead of 30 days. This also goes for the sign-ins you already have. For scripts and CI use an access key or a signing key.
- `ddc login --key` asks for the access key ID and then the secret access key, as the console shows them. Reading the secret from a file or a pipe works as before.

### Fixed

- Giving the key's ID instead of its secret now says so.

## 0.3.2 - 2026-12-29

A change is no longer sent twice when the connection drops.

### Fixed

- Some changes, such as attaching a disk, could reach DataDack twice when the connection dropped at the wrong moment. They are now sent once, and the CLI tells you if it does not know whether the change took effect.

## 0.3.1 - 2026-12-27

Settings are in a folder with the new name.

### Changed

- Settings and sign-ins that are kept in files are now in `~/.ddc` instead of `~/.datadack`. The first command you run moves the folder, so you stay signed in. `DATADACK_CONFIG_DIR` still chooses another one.

### Fixed

- On Windows, an update now also renews the copy with the old name, `datadack`.

## 0.3.0 - 2026-12-27

The command is now `ddc`, short for DataDack Cloud.

### Changed

- You type `ddc` instead of `datadack`, as in `ddc compute list-vms`. Manual pages have the new name too, as in `man ddc-compute-list-vms`.
- If you already have the CLI, `datadack` keeps working beside `ddc`, so your scripts do not break. Version 0.2.0 moves to the new name when it updates itself. For older versions, run the install line once more.
- A new install has only `ddc`. In a CI job that installs the latest version, change `datadack` to `ddc`.
- Your settings and sign-in stay as they are, in `~/.datadack`. The variables, such as `DATADACK_ACCESS_KEY`, keep their names.

## 0.2.0 - 2026-12-27

The CLI keeps itself up to date.

### Added

- `datadack update` installs the latest version, and `datadack update --check` only says if there is one.
- `datadack update --version 1.2.0` installs one version, older or newer, and stays on it.
- Automatic updates. When you use the CLI in a terminal, it looks for a new version on GitHub once a day, in the background, and installs it. It never does so in CI or when the output goes to a file or another program.
- `datadack update --auto notify` only tells you about new versions, and `--auto off` stops looking. `DATADACK_AUTO_UPDATE` does the same for one computer or job.

Versions before this one cannot update themselves. Run the install line once more to get it.

## 0.1.2 - 2026-12-26

A simpler install command for Windows, and clearer help.

### Changed

- On Windows, the install command is now `irm https://github.com/DataDack/cli/releases/latest/download/install.ps1 | iex`, run in PowerShell. It no longer needs `-ExecutionPolicy Bypass`.

### Fixed

- Help pages could show a broken rupee sign where a line ended.
- Help pages said "a account" in some places.

## 0.1.1 - 2026-12-25

The CLI is open source, and anyone can install it with one line.

### Changed

- The source code is public under the Apache 2.0 licence.
- Installing no longer needs a GitHub account or the GitHub CLI. One line downloads the latest release on Linux, macOS and Windows.

## 0.1.0 - 2026-12-25

The first release: 270 commands for compute, networking, firewall, storage, billing, account, and regions and prices.

### Added

- `datadack login` signs you in with your browser. Over SSH, it prints a page to open on your own computer and finishes by itself once you approve.
- Access keys and Ed25519 signing keys for servers and CI jobs.
- Tables with colour for people, and JSON, YAML or tab-separated text for scripts. `--query` and `--columns` pick what to show.
- Ids such as `VM-17`, the same as in the console, in tables and in every option that takes an id.
- Tab suggestions for commands, options and your own resources in bash, zsh, fish and PowerShell.
- `--wait` to wait until the work has finished, and `--all` to read every page of a list.
- A question before anything is deleted or charged. `--yes` skips it.
- Automatic retries that do not create something twice, on the requests that support it.
- A help page for every command, also as manual pages on Linux and macOS.
- Installers for Linux, macOS and Windows that need no admin rights and check every download.
