// Builds a page that tries to run code, with the configuration of the site. A
// pull request that changes only Markdown must not be able to do that.
import assert from 'node:assert/strict'
import { cp, mkdir, mkdtemp, readFile, rm, symlink, writeFile } from 'node:fs/promises'
import { existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { build } from 'vitepress'

const root = await mkdtemp(join(tmpdir(), 'golyze-site-'))
const marker = join(root, 'ran-at-build')
const page = `# Heading {{ 191+1146 }}

<!-- {{ 191+1146 }} -->

Text {{ 191+1146 }}, code \`{{ 191+1146 }}\` and [a link {{ 191+1146 }}](cli.md "{{ 191+1146 }}"){:title="191+1146" onclick="run()"}.

- Item {{ 191+1146 }}

| {{ 191+1146 }} |
|---|
| {{ 191+1146 }} |

::: tip {{ 191+1146 }}
{{ 191+1146 }}
:::

\`\`\`js [{{ 191+1146 }}]
{{ 191+1146 }}
\`\`\`

<<< ../secret.txt

<Component :value="191+1146" />

<script setup>
if (import.meta.env.SSR) {
  const { writeFileSync } = await import(/* @vite-ignore */ 'node:' + 'fs')
  writeFileSync(${JSON.stringify(marker)}, '')
}
</script>
`

try {
  const site = join(root, 'site')
  await mkdir(join(root, 'docs'))
  await cp(join(import.meta.dirname, '.vitepress/config.mjs'), join(site, '.vitepress/config.mjs'))
  await symlink(join(import.meta.dirname, 'node_modules'), join(site, 'node_modules'))
  await writeFile(join(root, 'secret.txt'), 'content of another file')
  await writeFile(join(root, 'docs/cli.md'), '# Command line\n')
  await writeFile(join(root, 'docs/README.md'), page)
  await build(site)
  const html = await readFile(join(site, '.vitepress/dist/index.html'), 'utf8')
  assert(!existsSync(marker), 'a script in a page ran during the build')
  assert(!html.includes('1337'), 'an expression in a page was evaluated')
  assert(!/<[^>]*\sonclick=/.test(html), 'a page set an attribute')
  assert(!html.includes('content of another file'), 'a page included another file')
  assert(html.includes('Text {{ 191+1146 }}'), 'the text of the page is missing')
} finally {
  await rm(root, { recursive: true, force: true })
}
console.log('A page cannot run code.')
