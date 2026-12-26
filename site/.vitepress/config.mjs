import { posix } from 'node:path'
import { fileURLToPath } from 'node:url'

const repo = 'https://github.com/golyze/golyze/blob/main/'

// The published pages. A link to any other file goes to GitHub.
const pages = {
  README: 'Overview',
  cli: 'Command line',
  rules: 'Rules',
  configuration: 'Configuration',
  'custom-rules': 'Custom rules',
  editors: 'Editors',
  benchmarks: 'Benchmarks',
}
const published = new Set(Object.keys(pages).map(page => `docs/${page}.md`))

export default {
  title: 'golyze',
  description: 'Documentation of golyze, a Go linter for AI coding agents',
  srcDir: '../docs',
  srcExclude: ['design.md', 'performance-log.md', 'third-party-licenses.md', 'brand/**'],
  rewrites: { 'README.md': 'index.md' },
  vite: {
    publicDir: fileURLToPath(new URL('../public', import.meta.url)),
    // The pages are outside this directory, where Vite does not find vue.
    resolve: {
      alias: [{ find: /^vue(?=\/|$)/, replacement: fileURLToPath(new URL('../node_modules/vue', import.meta.url)) }],
    },
  },
  themeConfig: {
    search: { provider: 'local' },
    outline: [2, 3],
    sidebar: Object.entries(pages).map(([page, text]) => ({ text, link: page === 'README' ? '/' : `/${page}` })),
  },
  markdown: {
    // VitePress compiles Markdown as a Vue template, which runs code of a page
    // during the build. The settings below leave nothing in it to run, and
    // check-plain.mjs tests them.
    html: false,
    attrs: { disable: true },
    // The heading IDs of GitHub, so that `cli.md#cache` works in both places.
    anchor: {
      slugify: s => s.trim().toLowerCase().replace(/[^\p{L}\p{M}\p{N}\p{Pc}\- ]/gu, '').replace(/ /g, '-'),
    },
    config(md) {
      md.block.ruler.disable('snippet')
      const render = md.renderer.render
      md.renderer.render = (...args) => render.apply(md.renderer, args).replaceAll('{{', '&#123;&#123;')
      // Without HTML, the comment at the top of a generated page would show.
      md.block.ruler.before('paragraph', 'comment', (state, line, _end, silent) => {
        if (!/^<!--(?:(?!-->).)*-->$/.test(state.getLines(line, line + 1, 0, false).trim())) return false
        if (!silent) state.line = line + 1
        return true
      })
      md.core.ruler.push('repo-links', state => {
        for (const token of state.tokens.flatMap(t => t.children ?? [])) {
          const href = token.type === 'link_open' && token.attrGet('href')
          if (!href || /^([a-z]+:|#)/.test(href)) continue
          const target = posix.join('docs', posix.dirname(state.env.relativePath), href)
          if (!published.has(target.replace(/#.*/, ''))) token.attrSet('href', repo + target)
        }
      })
    },
  },
}
