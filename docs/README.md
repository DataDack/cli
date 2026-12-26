# CLI documentation

The text of [docs.datadack.cloud](https://docs.datadack.cloud/cli/). Read it
there; change it here.

- **Get started:** [Quickstart](quickstart.mdx), [Install and update](install.mdx), [Sign in](sign-in.mdx)
- **Use the CLI:** [Output formats](output.mdx), [Resource ids](resource-ids.mdx), [Input from a file](input-files.mdx), [Profiles](profiles.mdx), [Tab completion](tab-completion.mdx), [Built-in help](help.mdx)
- **Work safely:** [Confirmations and charges](confirmations.mdx), [Waiting for completion](waiting.mdx), [Safe retries](retries.mdx)
- **Automate:** [CI pipelines](ci.mdx), [Environment variables](environment-variables.mdx), [Exit codes](exit-codes.mdx)

## Change a guide

Edit its `.mdx` file and open a pull request. After the merge the site updates by
itself, within about 20 minutes. For a new guide, add its file name to
`menu.json`, which holds the order of the menu.

A guide starts with its title and a one-line description, and is Markdown after
that. Links to other pages are paths on the site: `/cli/output/`,
`/cli/compute/create-vm/`. The title of a code block goes after its language:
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

## What is not a guide

| Page | Comes from |
| --- | --- |
| Commands and options | the same text as `datadack help`, in `internal/catalog/data` |
| Plain names, such as "Launch a VM" | `titles.json`; every command needs one |
| Changelog | `CHANGELOG.md` |

Command pages and the changelog show the latest release, so they change with the
next one. Guides change as soon as they are merged: merge text about a new
command when it is released.

`go test ./internal/cli -run Docs` checks that every command and option a guide
names exists, that every command has a plain name, and that the menu is complete.
