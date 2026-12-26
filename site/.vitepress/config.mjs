import { readdirSync, readFileSync } from 'node:fs'
import { posix } from 'node:path'
import { fileURLToPath } from 'node:url'
import { checkSource, frontmatter, plainMarkdown, plainPages } from '../plain.mjs'
import { highlight, readme, startPage } from '../readme.mjs'

const docs = fileURLToPath(new URL('../../docs/', import.meta.url))
const repo = 'https://github.com/golyze/golyze'
const source = `${repo}/blob/main/`

// The heading IDs of GitHub, so that `cli.md#cache` works in both places.
const slugify = s => s.trim().toLowerCase().replace(/[^\p{L}\p{M}\p{N}\p{Pc}\- ]/gu, '').replace(/ /g, '-')

// The commands that a new user needs first. The others follow in the order of the page.
const first = ['golyze init', 'golyze run', 'golyze baseline', 'golyze baseline update', 'golyze explain']
const rank = name => first.includes(name) ? first.indexOf(name) : first.length
const commands = [...readFileSync(`${docs}cli.md`, 'utf8').matchAll(/^## `(golyze .+)`$/gm)]
  .map(([, name]) => name)
  .sort((a, b) => rank(a) - rank(b))
  .map(name => ({ text: name.replace('golyze ', ''), id: slugify(name) }))

// The published pages. A link to any other file goes to GitHub.
const page = (name, text, more) => ({ text, file: `${name}.md`, link: `/${name}.html`, ...more })
const menu = [
  { pages: [{ text: 'Overview', file: 'index.md', link: '/' }] },
  {
    title: 'Reference',
    pages: [page('rules', 'Rules'), page('cli', 'Command line', { children: commands }), page('configuration', 'Configuration')],
  },
  { title: 'Guides', pages: [page('custom-rules', 'Custom rules'), page('editors', 'Editors')] },
  { title: 'Speed', pages: [page('benchmarks', 'Benchmarks')] },
]
const published = new Set(menu.flatMap(group => group.pages).map(p => p.file).filter(file => file !== 'index.md'))
// The index of the search reads the pages without the plugin below.
for (const file of published) checkSource(file, readFileSync(docs + file, 'utf8'))
checkSource('index.md', startPage())

// VitePress needs a file for every page. The one of the start page is
// docs/README.md, whose text the sections of the README replace.
const overview = 'README.md'
const isStart = path => path === overview || path === 'index.md'

export default {
  title: 'golyze',
  description: 'golyze is a Go linter for AI agents: adopt analyzers gradually, then move them into go test',
  head: [
    ['meta', { name: 'color-scheme', content: 'light dark' }],
    ['link', { rel: 'icon', type: 'image/svg+xml', href: `data:image/svg+xml;base64,${readFileSync(`${docs}brand/favicon.svg`, 'base64')}` }],
  ],
  srcDir: '../docs',
  srcExclude: readdirSync(docs, { recursive: true }).filter(file => file.endsWith('.md') && file !== overview && !published.has(file)),
  rewrites: { [overview]: 'index.md' },
  // The styles follow the color scheme of the system without a script.
  appearance: false,
  scrollOffset: 84,
  vite: {
    plugins: [
      {
        name: 'start-page',
        enforce: 'pre',
        transform(_, id) {
          if (id !== docs + overview) return
          this.addWatchFile(readme)
          return startPage()
        },
      },
      plainPages(docs, new Set([overview, ...published])),
    ],
    publicDir: fileURLToPath(new URL('../public', import.meta.url)),
    // The pages are outside this directory, where Vite does not find vue.
    resolve: {
      alias: [{ find: /^vue(?=\/|$)/, replacement: fileURLToPath(new URL('../node_modules/vue', import.meta.url)) }],
    },
  },
  transformPageData(data) {
    if (data.relativePath === 'index.md') return { title: 'golyze: Go linter for AI agents', titleTemplate: false }
  },
  // Text in the fonts of the site from the first paint on.
  transformHead: ({ assets }) => assets.filter(file => /figtree.*\.woff2$/.test(file))
    .map(href => ['link', { rel: 'preload', as: 'font', type: 'font/woff2', crossorigin: '', href }]),
  themeConfig: {
    repo,
    menu,
    ruleCount: readFileSync(`${docs}rules.md`, 'utf8').match(/^\| \[?`/gm).length,
    added: highlight('Reports what your change added'),
    nav: [page('rules', 'Rules'), page('cli', 'Commands'), page('configuration', 'Configuration'), page('custom-rules', 'Custom rules')],
    github: [
      ['Design', 'docs/design.md'],
      ['Performance log', 'docs/performance-log.md'],
      ['Contributing', 'CONTRIBUTING.md'],
      ['Licenses', 'docs/third-party-licenses.md'],
      ['Brand', 'docs/brand/README.md'],
    ].map(([text, file]) => ({ text, link: source + file })),
    search: {
      provider: 'local',
      options: {
        // The name of the language above a code block is not a part of the text.
        _render: (text, env, md) => md.render(isStart(env.relativePath) ? startPage() : text, env).replace(/<span class="lang">.*?<\/span>/g, ''),
        miniSearch: {
          options: { storeFields: ['title', 'titles', 'text'] },
          _splitIntoSections: (file, html) => file.endsWith('/rules.md') ? rules(html) : undefined,
        },
      },
    },
  },
  markdown: {
    // GitHub shows none of these either.
    html: false,
    attrs: { disable: true },
    frontmatter,
    anchor: { slugify },
    headers: { level: [2, 3] },
    config(md) {
      plainMarkdown(md)
      // Without HTML, the comment at the top of a generated page would show.
      md.block.ruler.before('paragraph', 'comment', (state, line, _end, silent) => {
        if (!/^<!--(?:(?!-->).)*-->$/.test(state.getLines(line, line + 1, 0, false).trim())) return false
        if (!silent) state.line = line + 1
        return true
      })
      md.core.ruler.push('repo-links', ({ tokens, env }) => {
        const start = isStart(env.relativePath)
        const ids = new Set(tokens.map(t => t.type === 'heading_open' && t.attrGet('id')))
        for (const token of tokens.flatMap(t => t.children ?? [])) {
          const href = token.type === 'link_open' && token.attrGet('href')
          if (!href || /^[a-z]+:/.test(href)) continue
          if (href.startsWith('#')) {
            // A section of the README that the start page does not show.
            if (start && !ids.has(href.slice(1))) token.attrSet('href', repo + href)
            continue
          }
          const target = posix.join(start ? '.' : 'docs', href)
          const file = target.replace(/^docs\//, '')
          token.attrSet('href', target !== file && published.has(file.replace(/#.*/, '')) ? `./${file}` : source + target)
        }
      })
      md.core.ruler.push('start-page', ({ tokens, env, Token }) => {
        if (!isStart(env.relativePath)) return
        for (let i = tokens.length - 1; i >= 0; i--) {
          if (tokens[i].type !== 'heading_open' || tokens[i].tag !== 'h2') continue
          const open = new Token('part_open', 'div', 1)
          open.attrSet('class', `part ${tokens[i].attrGet('id')}`)
          tokens.splice(i, 0, open)
          const end = tokens.findIndex((t, j) => j > i && t.type === 'part_open')
          tokens.splice(end === -1 ? tokens.length : end, 0, new Token('part_close', 'div', -1))
        }
      })
      md.core.ruler.push('rules-page', ({ tokens, env, Token }) => {
        if (env.relativePath !== 'rules.md') return
        const place = new Token('filter_open', 'div', 1)
        place.attrSet('id', 'rule-filter')
        tokens.splice(tokens.findIndex(t => t.type === 'heading_open' && t.tag === 'h2'), 0, place, new Token('filter_close', 'div', -1))
        tokens.forEach((row, i) => {
          if (row.type !== 'tr_open' || tokens[i + 1].type !== 'td_open') return
          const [name, , recommended, fix] = tokens.slice(i, i + 14).filter(t => t.type === 'inline')
          const id = name.children.find(t => t.type === 'code_inline').content
          row.attrSet('id', id)
          const link = new Token('link_open', 'a', 1)
          link.attrs = [['class', 'permalink'], ['href', `#${id}`], ['aria-label', `Link to ${id}`]]
          const text = new Token('text', '', 0)
          text.content = '#'
          name.children.push(link, text, new Token('link_close', 'a', -1))
          for (const [cell, word] of [[recommended, 'recommended'], [fix, 'fix']]) {
            for (const t of cell.children) t.content = t.content.replace('✓', word)
          }
        })
      })
      // A wide table scrolls by itself. The list of rules turns into entries instead.
      md.renderer.rules.table_open = (_tokens, _i, _options, env) => env.relativePath === 'rules.md' ? '<table class="rules">\n' : '<div class="scroll" tabindex="0"><table>\n'
      md.renderer.rules.table_close = (_tokens, _i, _options, env) => env.relativePath === 'rules.md' ? '</table>\n' : '</table></div>\n'
    },
  },
}

// One entry of the search for each rule, so that a result leads to its row.
function* rules(html) {
  const text = part => part.replace(/<[^>]*>/g, '')
  const [, title, intro] = html.match(/<h1[^>]*>(.*?)<a.*?<\/h1>([\s\S]*?)<h2/)
  yield { anchor: '', titles: [title.trim()], text: text(intro) }
  for (const [, id, what] of html.matchAll(/<tr id="([^"]+)">\s*<td[^>]*>.*?<\/td>\s*<td[^>]*>(.*?)<\/td>/g)) yield { anchor: id, titles: [title.trim(), id], text: text(what) }
}
