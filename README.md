# DataDack CLI

Manage DataDack Cloud from a terminal or a CI job. One static binary, `datadack`.

## Build

Needs Go 1.26 or newer.

    make build        # bin/datadack
    make check        # gofmt, vet and the tests with the race detector

## Sign in

Create an access key in the console under IAM > Security credentials, then:

    datadack login --key                          # asks for the sk_ key, hidden
    datadack login --signing-key-file key.pem     # or an Ed25519 signing key
    datadack whoami

A key is never accepted as a flag value, because shells and process lists record
those. Pipe it instead: `datadack login --key < keyfile`.

The key goes to the OS keychain when there is one, otherwise to a 0600 file in
`~/.datadack/credentials` (choose with `--credential-store keychain|file`). A
saved key is only ever sent to the endpoint it was saved for.

`datadack configure` saves an endpoint, account and output format. Use
`--profile NAME` to keep several.

## Use

    datadack compute list-vms
    datadack compute list-vms --all -o json --query '[].id'
    datadack networking create-vpc --name web --region ap-south-3 --cidr 10.0.0.0/16 --wait
    datadack compute vm-power --instance-id ID --action stop --wait
    datadack compute create-vm --input vm.json

`datadack GROUP` lists a group's commands and `datadack GROUP COMMAND --help` its
flags. Object inputs take JSON or `file://PATH`; `--input FILE` (or `-`) gives
all inputs as one JSON object, and flags win over it.

* **Output.** Data goes to stdout, everything else to stderr. Tables show amounts
  in ₹. JSON is what the API returned, names and units included: wallet top-up
  and payment amounts are in paise there.
* **Confirmation.** Commands that cannot be undone ask you to type the resource's
  id; commands that charge the wallet ask first. `--yes` skips both. Without a
  terminal and without `--yes` they refuse to run.
* **VM price.** `create-vm` shows the machine type's price before asking. A larger
  boot disk and a static IP are charged on top and are not in that figure.
* **Retries.** Reads are retried on 429 and 5xx. Writes are retried only on the
  routes that honour an idempotency key (listed in
  `internal/catalog/data/idempotent_routes.txt`). After any other write whose outcome
  is unknown, the CLI says so; check before running it again.
* **Completion.** `datadack completion bash|zsh|fish|powershell`.

## CI

| Variable | Meaning |
| --- | --- |
| `DATADACK_ACCESS_KEY` | the sk_ key; nothing is written to disk |
| `DATADACK_ACCOUNT_ID` | account to act in; a key tied to one account needs none |
| `DATADACK_PROFILE` | saved profile to use |
| `DATADACK_ENDPOINT` | API address, default `https://console.datadack.cloud` |
| `DATADACK_CONFIG_DIR` | settings directory, default `~/.datadack` |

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

## How it is built

Commands come from the platform's MCP tool catalogue, vendored in
`internal/catalog/data` (`SOURCE` records the commit). `make sync` refreshes it
from a `cloud_platform` checkout beside this one; the tests then say what needs a
decision, such as a new command that charges money.

* **Switch on a group:** add it to `enabledGroups` in
  `internal/catalog/overrides.go`, run
  `go test ./internal/catalog -update`, and commit `names.lock`.
* **Stable names:** `names.lock` lists every command and flag. A test fails when
  one disappears.
* **Rename the command:** change `internal/brand/brand.go`, and the copy in
  `.goreleaser.yaml` that a test compares with it.
* **Another way to sign in:** implement `auth.Credential`.

Not available: `update-sso-application`, `update-sso-brand` and
`update-sso-configuration`, which the server handles in Go code rather than by a
request template.
