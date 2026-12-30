# CLI documentation

The text of [docs.datadack.cloud](https://docs.datadack.cloud/cli/). Read it
there; change it here.

```
docs
├── guides                 what to read, in the order of the site's menu
│   ├── menu.json
│   ├── get-started
│   ├── use-the-cli
│   ├── work-safely
│   └── automate
└── modules                the command reference: a folder for each module
    ├── compute
    ├── autoscaling
    ├── load-balancing
    ├── networking
    ├── vpn
    ├── firewall
    ├── storage
    ├── dedicated
    ├── gameservers
    ├── hosting
    ├── serverless
    ├── api-gateway
    ├── managed-apps
    ├── automations
    ├── domains
    ├── monitoring
    ├── iam
    ├── sso
    ├── billing
    ├── account
    ├── support
    ├── integrations
    ├── catalog
    └── setup              login, configure and the other commands without a module
```

## Guides

- **Get started:** [Quickstart](guides/get-started/quickstart.mdx), [Install and update](guides/get-started/install.mdx), [Sign in](guides/get-started/sign-in.mdx)
- **Use the CLI:** [Output formats](guides/use-the-cli/output.mdx), [Resource ids](guides/use-the-cli/resource-ids.mdx), [Input from a file](guides/use-the-cli/input-files.mdx), [Profiles](guides/use-the-cli/profiles.mdx), [Tab completion](guides/use-the-cli/tab-completion.mdx), [Built-in help](guides/use-the-cli/help.mdx)
- **Work safely:** [Confirmations and charges](guides/work-safely/confirmations.mdx), [Waiting for completion](guides/work-safely/waiting.mdx), [Safe retries](guides/work-safely/retries.mdx)
- **Automate:** [CI pipelines](guides/automate/ci.mdx), [Environment variables](guides/automate/environment-variables.mdx), [Exit codes](guides/automate/exit-codes.mdx)

### Change one

Edit its `.mdx` file and open a pull request. After the merge the site updates by
itself, within about 20 minutes. For a new guide, put the file in
the folder of its section and add its name to `menu.json`. The address is
`/cli/` and the file's name, without the folder, so moving a guide to another
section breaks no link and no two guides may have the same name.

A guide starts with its title and a one-line description, and is Markdown after
that. Links to other pages are paths on the site: `/cli/output/`,
`/reference/compute/create-vm/`. The title of a code block goes after its language:
` ```sh title="Sample" `. Three things go beyond Markdown:

```mdx
<Note title="Good to know">
One short paragraph. With type="warning" for money and data loss.
</Note>

<Tabs labels={["Linux and macOS", "Windows"]}>
<Tab>

Text or code.

</Tab>
<Tab>

The same for Windows.

</Tab>
</Tabs>

<Steps>
<Step title="Install">

Text or code.

</Step>
</Steps>
```

No other tags, imports or `{...}` outside code: the site refuses to build them.

Do not line text up with spaces, because the site's font is not monospaced. Use a
table.

## Modules

Each folder has a `names.json`: the plain names the site shows for the module, its
sections and its commands, such as "Launch a VM" for `create-vm`. Every command
needs one.

The rest of a command's page is the text of `ddc help`, which is in
[`internal/catalog/data`](../internal/catalog/data). Those pages, and the
changelog from [`CHANGELOG.md`](../CHANGELOG.md), show the latest release, so they
change with the next one. Guides change as soon as they are merged: merge text
about a new command when it is released.

## Check

`go test ./internal/cli -run Docs` checks that every command and option a guide
names exists, that every command has a plain name, and that the menu is complete.
