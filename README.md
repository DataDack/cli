# DataDack CLI

Manage DataDack Cloud from a terminal or a CI job. One static binary, `ddc`
(short for DataDack Cloud; before 0.3.0 it was `datadack`).

**Documentation: [docs.datadack.cloud](https://docs.datadack.cloud/cli/)**, with a
[quickstart](https://docs.datadack.cloud/cli/quickstart/), guides, every
[command](https://docs.datadack.cloud/reference/) and the
[changelog](https://docs.datadack.cloud/cli/changelog/).

## Install

**Linux and macOS**

```sh
curl -fsSL https://cli.datadack.cloud/install.sh | sh
```

**Windows**, in PowerShell

```powershell
irm https://cli.datadack.cloud/install.ps1 | iex
```

Then open a new terminal and run `ddc login`. After that the CLI
updates itself; see [Update](#update).

| | Linux and macOS | Windows |
| --- | --- | --- |
| Command | `~/.local/bin`, or `/usr/local/bin` for root | `%LOCALAPPDATA%\Programs\datadack`, added to your PATH |
| Manual pages, bash suggestions | `~/.local/share`, or `/usr/local/share` for root | none |

No admin rights are needed. Every download is checked against the release's
`checksums.txt`. `DATADACK_VERSION=1.2.0` installs that version, and
`DATADACK_INSTALL_DIR` chooses another folder. To remove the CLI, run
`ddc logout` and delete the command.

## Update

    ddc update                   # the latest version, now
    ddc update --check           # only look
    ddc update --version 1.2.0   # one version, and stay on it
    ddc update --auto notify     # on (the default), notify or off

In a terminal the CLI looks for a new version once a day, in the background, and
installs it. It never does so in CI or when the output is piped, and it
checks each download as the installer does. `DATADACK_AUTO_UPDATE` wins over
the saved setting.

## Sign in

    ddc login                                # opens your browser; you pick the account
    ddc login --key                          # asks for the access key ID and secret
    ddc login --signing-key-file key.pem     # or an Ed25519 signing key
    ddc whoami

A key is never accepted as a flag value, because shells and process lists record
those. Pipe the secret instead: `ddc login --key < keyfile`.

`ddc login` opens the console. You approve there and pick one account; the
sign-in works in that account only and ends after 24 hours. Over SSH, or with
`--no-browser`, it prints a page to open on your own computer and finishes by
itself once you approve there. `ddc logout`, or Security credentials >
Connected apps in the console, ends it sooner. For another account use another
`--profile`.

Access keys come from the console, under IAM > Security credentials. In CI set
`DATADACK_ACCESS_KEY` instead of signing in.

The sign-in goes to the OS keychain when there is one, otherwise to a 0600 file in
`~/.ddc/credentials` (choose with `--credential-store keychain|file`). A
saved one is only ever sent to the endpoint it was made for.

`ddc configure` saves an endpoint, account and output format. Use
`--profile NAME` to keep several.

## Use

    ddc compute list-vms
    ddc compute list-vms --all -o json --query '[].id'
    ddc networking create-vpc --name web --region ap-south-3 --cidr 10.0.0.0/16 --wait
    ddc compute vm-power --instance-id ID --action stop --wait
    ddc compute create-vm --input vm.json

Object inputs take JSON or `file://PATH`; `--input FILE` (or `-`) gives
all inputs as one JSON object, and flags win over it.

* **Output.** `--output table` (the default), `json`, `yaml` or `text`, which is
  tab-separated values for scripts. Data goes to stdout, everything else to
  stderr. Tables show amounts in ₹; the others are what the API returned, so
  wallet top-up and payment amounts are in paise there. A table is boxed and cut
  to fit only on a terminal.
* **Ids.** Tables show the console's ids (`VM-17`), and every option that takes an
  id accepts them; the CLI looks up the UUID, which is all the API takes. The other
  formats keep the UUID. `completions.json` holds the prefix as `serial`: set it
  only for compute_manager resources, whose count is shared by all accounts.
* **Colour.** On a terminal only. `--color on|off` or `NO_COLOR` decides otherwise.
* **Confirmation.** Commands that cannot be undone ask you to type the resource's
  id; commands that charge the wallet ask first. `--yes` skips both. Without a
  terminal and without `--yes` they refuse to run.
* **VM price.** `create-vm` shows the machine type's price before asking. A larger
  boot disk and a static IP are charged on top and are not in that figure.
* **Retries.** Reads are retried on 429 and 5xx. Writes are retried only on the
  routes that honour an idempotency key (listed in
  `internal/catalog/data/idempotent_routes.txt`). After any other write whose outcome
  is unknown, the CLI says so; check before running it again.
* **Tab.** See below.

## Help

    ddc help                       # the manual
    ddc compute                    # a module's commands
    ddc compute create-vm help     # a command's options and examples
    man ddc-compute-create-vm      # the same, on Linux and macOS

`--help` works too. Help opens in `DATADACK_PAGER`, `PAGER` or `less`; `--no-pager`
prints it.

## Tab suggestions

The installer sets up bash, which needs the `bash-completion` package. For another
shell load `ddc completion zsh|fish|powershell` from its startup file.

Tab suggests modules, commands, flags (required ones first) and values:

    ddc compute <Tab>                             # the module's commands
    ddc compute create-vm <Tab>                   # its flags
    ddc compute get-vm --instance-id <Tab>        # your VMs, with name and status
    ddc compute create-vm --vpc-id ID --subnet-id <Tab>   # subnets of that VPC

Values are read from the API with your saved key, so sign in first. A tab press
only ever reads, never prompts, and gives up after 4 seconds.

## CI

| Variable | Meaning |
| --- | --- |
| `DATADACK_ACCESS_KEY` | the sk_ key; nothing is written to disk |
| `DATADACK_ACCOUNT_ID` | account to act in; a key tied to one account needs none |
| `DATADACK_PROFILE` | saved profile to use |
| `DATADACK_ENDPOINT` | API address, default `https://console.datadack.cloud` |
| `DATADACK_CONFIG_DIR` | settings directory, default `~/.ddc` |
| `DATADACK_AUTO_UPDATE` | what to do about new versions: `on`, `notify` or `off` |
| `DATADACK_PAGER` | program that shows help; empty for none |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | done |
| 1 | the API refused the request, or another error |
| 2 | wrong command, flag or input |
| 3 | not signed in, or the key was refused |
| 4 | not allowed |
| 5 | not found |
| 6 | conflict |
| 7 | API unreachable, rate limited or failing |
| 8 | `--wait` ended in a failure or ran out of time |
| 9 | not confirmed |
| 130 | interrupted |

## Develop

Needs Go 1.26 or newer.

    make build        # bin/ddc
    make install      # the same places as install.sh, from this checkout
    make check        # gofmt, vet and the tests with the race detector

The guides on [docs.datadack.cloud](https://docs.datadack.cloud/cli/) are in
[`docs`](docs). The command pages there are made from the help text, with the
hidden command `ddc docs-json`.

## Release

Write what is new in `CHANGELOG.md`: a section such as `## 1.2.0 - 2026-12-25`.
It becomes the text of the release and a part of the docs site, and a tag without
one is refused. Then tag a commit on `main`:

    git switch main && git pull
    git tag v1.2.0 && git push origin v1.2.0

`.github/workflows/release.yml` tests it, builds Linux, macOS and Windows for amd64
and arm64, and publishes a GitHub release with the archives, `checksums.txt`,
`install.sh` and `install.ps1`. The version is the tag's. A tag such as
`v1.2.0-rc.1` becomes a pre-release: installed only when `DATADACK_VERSION` names
it. Run the workflow by hand to build without publishing, or `make snapshot` here.

The builds are not signed by Apple or Microsoft.

## How it is built

Each module is a folder in `internal/catalog/data`, laid out the way the AWS CLI
lays out a service:

| File | Holds | Written |
| --- | --- | --- |
| `service.json` | every operation, its inputs and its route | by `make sync`; do not edit |
| `customizations.json` | names, wording, and which commands charge money | here |
| `paginators.json` | where a list keeps its rows, and how `--all` reads on | here |
| `waiters.json` | the status `--wait` waits for, where it is not obvious | here |
| `completions.json` | what tab suggests for each input | here |
| `examples.json` | the examples on a command's help page | here |
| `sections.json` | the headings commands are listed under, by tab and in help | here |

`inputs.json`, beside the folders, explains inputs that mean the same everywhere.

`make sync` refreshes every `service.json` from the platform's MCP tool catalogue
in a checkout of the platform beside this one, which only DataDack staff have
(`SOURCE` records the commit). The tests then say what a new command still needs: a review if it mentions money, a
paginator if it is a list, a suggestion for each id, a one-line summary, and help
for every option in words meant for customers.

* **Switch on a module:** add it to `enabledModules` in
  `internal/catalog/module.go`, add what the tests ask for, run
  `go test ./internal/catalog -update`, and commit `names.lock`.
* **Stable names:** `names.lock` lists every command and flag. A test fails when
  one disappears.
* **Rename the command:** change `internal/brand/brand.go`, and the copy in
  `.goreleaser.yaml` that a test compares with it.
* **Another way to sign in:** implement `auth.Credential`.

Not commands: `update-sso-application`, `update-sso-brand` and
`update-sso-configuration`, which the server handles in Go code rather than by a
request template, and the operations with a `leave_out` in `customizations.json`,
which do not do what they say yet. `TestUnsupportedToolsAreKnown` lists them all.

## Licence

[Apache 2.0](LICENSE). The licence does not cover the DataDack name and logo.
