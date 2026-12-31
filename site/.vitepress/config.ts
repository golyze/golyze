import { copyFileSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join, posix } from 'node:path';
import { fileURLToPath } from 'node:url';
import { type DefaultTheme, defineConfigWithTheme, type HeadConfig, type MarkdownEnv } from 'vitepress';
import { consoleCommands } from '../console.ts';
import { installExamples, installWays } from '../install.ts';
import { moved } from '../moved.ts';
import { asMarkdown, describe } from '../pages.ts';
import { checkSource, frontmatter, type PageState, plainMarkdown, plainPages } from '../plain.ts';
import { highlight, readme, startPage } from '../readme.ts';
import { restoreInstall } from './theme/install.ts';
import type { MenuGroup, MenuPage, ThemeConfig } from './theme/types.ts';

const docs = fileURLToPath(new URL('../../docs/', import.meta.url));
const repo = 'https://github.com/golyze/golyze';
const source = `${repo}/blob/main/`;
const home = 'https://golyze.dev/';

// The heading IDs of GitHub, so that `cli.md#cache` works in both places.
const slugify = (s: string) =>
  s
    .trim()
    .toLowerCase()
    .replace(/[^\p{L}\p{M}\p{N}\p{Pc}\- ]/gu, '')
    .replace(/ /g, '-');

// The published pages. A link to any other file goes to GitHub.
const page = (name: string, text: string, children: MenuPage[] = []): MenuPage => ({
  text,
  file: `${name}.md`,
  link: `/${name}.html`,
  children,
});

// The commands that a new user needs first. The others follow in the order of
// the table in cli.md, whose rows link to their pages.
const first = ['cli-init', 'cli-run', 'cli-baseline', 'cli-baseline-update', 'cli-explain'];
const rank = (name: string) => (first.includes(name) ? first.indexOf(name) : first.length);
const rows = readFileSync(`${docs}cli.md`, 'utf8').matchAll(/^\| \[`golyze .*?`\]\((cli-[a-z-]+)\.md\)/gm);
const commands = [...new Set([...rows].map(([, name]) => name))]
  .sort((a, b) => rank(a) - rank(b))
  .map((name) => page(name, name.replace('cli-', '').replaceAll('-', ' ')));
const menu: MenuGroup[] = [
  {
    pages: [
      { text: 'Overview', file: 'index.md', link: '/', children: [] },
      page('getting-started', 'Getting started'),
      page('what-golyze-reports', 'What golyze reports'),
    ],
  },
  {
    title: 'Reference',
    pages: [
      page('rules', 'Rules'),
      page('recommended-rules', 'Recommended rules'),
      page('cli', 'Command line', commands),
      page('run-messages', 'Messages of a run'),
      page('configuration', 'Configuration'),
    ],
  },
  {
    title: 'Guides',
    pages: [
      page('coding-agents', 'Coding agents'),
      page('new-findings', 'New findings'),
      page('fixes', 'Fixes'),
      page('adopt-an-analyzer', 'Adopt an analyzer'),
      page('golangci-lint', 'For golangci-lint users'),
      page('custom-rules', 'Custom rules'),
      page('editors', 'Editors'),
    ],
  },
  { title: 'Speed', pages: [page('benchmarks', 'Benchmarks')] },
];
const published = new Set(
  menu
    .flatMap((group) => group.pages.flatMap((p) => [p, ...p.children]))
    .map((p) => p.file)
    .filter((file) => file !== 'index.md'),
);
// The index of the search reads the pages without the plugin below.
for (const file of published) checkSource(file, readFileSync(docs + file, 'utf8'));
checkSource('index.md', startPage());

// The new places of headings, as links. Each has to be there.
const forward = Object.fromEntries(
  Object.entries(moved).map(([from, to]) => {
    const [file, id] = to.split('#');
    const headings = [...readFileSync(docs + file, 'utf8').matchAll(/^#+ (.+)$/gm)].map(([, title]) => slugify(title));
    if (!published.has(file) || (id && !headings.includes(id)))
      throw new Error(`site/moved.ts leads ${from} to ${to}, which is not there`);
    return [from, `/${to.replace('.md', '.html')}`];
  }),
);

// VitePress needs a file for every page. The one of the start page is
// docs/README.md, whose text the sections of the README replace.
const overview = 'README.md';
const isStart = (path?: string) => path === overview || path === 'index.md';

export default defineConfigWithTheme<ThemeConfig & Pick<DefaultTheme.Config, 'search'>>({
  title: 'golyze',
  description: 'golyze is a Go linter for AI agents: adopt analyzers gradually, then move them into go test',
  head: [
    ['meta', { name: 'color-scheme', content: 'light dark' }],
    ['script', {}, restoreInstall],
    [
      'link',
      {
        rel: 'icon',
        type: 'image/svg+xml',
        href: `data:image/svg+xml;base64,${readFileSync(`${docs}brand/favicon.svg`, 'base64')}`,
      },
    ],
  ],
  srcDir: '../docs',
  srcExclude: readdirSync(docs, { encoding: 'utf8', recursive: true }).filter(
    (file) => file.endsWith('.md') && file !== overview && !published.has(file),
  ),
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
          if (id !== docs + overview) return;
          this.addWatchFile(readme);
          return startPage();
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
    if (data.relativePath === 'index.md') return { title: 'golyze: Go linter for AI agents', titleTemplate: false };
    if (published.has(data.relativePath))
      return { description: describe(readFileSync(docs + data.relativePath, 'utf8')) };
  },
  buildEnd({ outDir, site }) {
    copyFileSync(`${docs}brand/golyze-social-preview.png`, join(outDir, 'social-preview.png'));
    // The pages as Markdown for agents, and the list of them that they look for.
    const file = (name: string) => readFileSync(docs + name, 'utf8');
    for (const name of published) writeFileSync(join(outDir, name), asMarkdown(file(name), published, repo));
    const lists = menu.map(({ title = 'Start', pages }) => {
      const all = pages.flatMap((p) => [p, ...p.children]).filter((p) => published.has(p.file));
      const name = (p: MenuPage) => (p.file.startsWith('cli-') ? `golyze ${p.text}` : p.text);
      const items = all.map((p) => `- [${name(p)}](${home}${p.file}): ${describe(file(p.file))}`);
      return `## ${title}\n\n${items.join('\n')}\n`;
    });
    writeFileSync(join(outDir, 'llms.txt'), `# golyze\n\n> ${site.description}\n\n${lists.join('\n')}`);
  },
  // Text in the fonts of the site from the first paint on.
  transformHead: ({ assets, pageData, title, description }) => [
    ...assets
      .filter((file) => /figtree.*\.woff2$/.test(file))
      .map((href): HeadConfig => ['link', { rel: 'preload', as: 'font', type: 'font/woff2', crossorigin: '', href }]),
    ...Object.entries({
      'og:type': 'website',
      'og:site_name': 'golyze',
      'og:title': title,
      'og:description': description,
      'og:url': home + pageData.relativePath.replace(/(?:index)?\.md$/, ''),
      'og:image': `${home}social-preview.png`,
    }).map(([property, content]): HeadConfig => ['meta', { property, content }]),
    ['meta', { name: 'twitter:card', content: 'summary_large_image' }],
    ...(published.has(pageData.relativePath)
      ? [['link', { rel: 'alternate', type: 'text/markdown', href: `/${pageData.relativePath}` }] satisfies HeadConfig]
      : []),
  ],
  themeConfig: {
    repo,
    menu,
    moved: forward,
    edit: `${repo}/edit/main/docs/`,
    generated: [...published].filter((file) => readFileSync(docs + file, 'utf8').startsWith('<!-- Generated')),
    ruleCount: readFileSync(`${docs}rules.md`, 'utf8').match(/^\| \[?`/gm)!.length,
    added: highlight('Reports what your change added'),
    install: installWays(docs),
    nav: [
      page('getting-started', 'Getting started'),
      page('rules', 'Rules'),
      page('cli', 'Commands'),
      page('configuration', 'Configuration'),
      page('custom-rules', 'Custom rules'),
    ],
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
        _render: (text, env, md) =>
          md.render(isStart(env.relativePath) ? startPage() : text, env).replace(/<span class="lang">.*?<\/span>/g, ''),
        // The types leave out storeFields, and that a page may keep the usual sections.
        miniSearch: {
          options: { storeFields: ['title', 'titles', 'text'] },
          _splitIntoSections: (file, html) => (file.endsWith('/rules.md') ? rules(html) : undefined),
        } as DefaultTheme.LocalSearchOptions['miniSearch'],
      },
    },
  },
  markdown: {
    // GitHub shows none of these either.
    html: false,
    attrs: { disable: true },
    theme: { light: 'github-light-default', dark: 'github-dark-default' },
    codeTransformers: [consoleCommands],
    frontmatter,
    anchor: { slugify },
    headers: { level: [2, 3] },
    config(md) {
      plainMarkdown(md);
      installExamples(md);
      // Without HTML, the comment at the top of a generated page would show.
      md.block.ruler.before('paragraph', 'comment', (state, line, _end, silent) => {
        if (!/^<!--(?:(?!-->).)*-->$/.test(state.getLines(line, line + 1, 0, false).trim())) return false;
        if (!silent) state.line = line + 1;
        return true;
      });
      md.core.ruler.push('repo-links', ({ tokens, env }: PageState) => {
        const start = isStart(env.relativePath);
        const ids = new Set(tokens.map((t) => t.type === 'heading_open' && t.attrGet('id')));
        for (const token of tokens.flatMap((t) => t.children ?? [])) {
          let href = token.type === 'link_open' && token.attrGet('href');
          if (!href) continue;
          // The README links to golyze.dev, and a preview has to show its own pages.
          if (start && href.startsWith(home)) href = href.slice(home.length).replace(/^[^#]+/, 'docs/$&.md');
          if (/^[a-z]+:/.test(href)) continue;
          if (href.startsWith('#')) {
            // A section of the README that the start page does not show.
            if (start && !ids.has(href.slice(1))) token.attrSet('href', repo + href);
            continue;
          }
          const target = posix.join(start ? '.' : 'docs', href);
          const file = target.replace(/^docs\//, '');
          token.attrSet(
            'href',
            target !== file && published.has(file.replace(/#.*/, '')) ? `./${file}` : source + target,
          );
        }
      });
      md.core.ruler.push('start-page', ({ tokens, env, Token }: PageState) => {
        if (!isStart(env.relativePath)) return;
        for (let i = tokens.length - 1; i >= 0; i--) {
          if (tokens[i].type !== 'heading_open' || tokens[i].tag !== 'h2') continue;
          const open = new Token('part_open', 'div', 1);
          open.attrSet('class', `part ${tokens[i].attrGet('id')}`);
          tokens.splice(i, 0, open);
          const end = tokens.findIndex((t, j) => j > i && t.type === 'part_open');
          tokens.splice(end === -1 ? tokens.length : end, 0, new Token('part_close', 'div', -1));
        }
      });
      md.core.ruler.push('rules-page', ({ tokens, env, Token }: PageState) => {
        if (env.relativePath !== 'rules.md') return;
        const place = new Token('filter_open', 'div', 1);
        place.attrSet('id', 'rule-filter');
        tokens.splice(
          tokens.findIndex((t) => t.type === 'heading_open' && t.tag === 'h2'),
          0,
          place,
          new Token('filter_close', 'div', -1),
        );
        tokens.forEach((row, i) => {
          if (row.type !== 'tr_open' || tokens[i + 1].type !== 'td_open') return;
          const [name, , , fix] = tokens.slice(i, i + 14).filter((t) => t.type === 'inline');
          const id = name.children!.find((t) => t.type === 'code_inline')!.content;
          row.attrSet('id', id);
          const link = new Token('link_open', 'a', 1);
          link.attrs = [
            ['class', 'permalink'],
            ['href', `#${id}`],
            ['aria-label', `Link to ${id}`],
          ];
          const text = new Token('text', '', 0);
          text.content = '#';
          name.children!.push(link, text, new Token('link_close', 'a', -1));
          for (const t of fix.children!) t.content = t.content.replace('✓', 'fix');
        });
      });
      // A wide table scrolls by itself. The list of rules turns into entries instead.
      md.renderer.rules.table_open = (_tokens, _i, _options, env: MarkdownEnv) =>
        env.relativePath === 'rules.md' ? '<table class="rules">\n' : '<div class="scroll" tabindex="0"><table>\n';
      md.renderer.rules.table_close = (_tokens, _i, _options, env: MarkdownEnv) =>
        env.relativePath === 'rules.md' ? '</table>\n' : '</table></div>\n';
    },
  },
});

// One entry of the search for each rule, so that a result leads to its row.
function* rules(html: string): Generator<{ anchor: string; titles: string[]; text: string }> {
  const text = (part: string) => part.replace(/<[^>]*>/g, '');
  const [, title, intro] = html.match(/<h1[^>]*>(.*?)<a.*?<\/h1>([\s\S]*?)<h2/)!;
  yield { anchor: '', titles: [title.trim()], text: text(intro) };
  for (const [, id, what] of html.matchAll(/<tr id="([^"]+)">\s*<td[^>]*>.*?<\/td>\s*<td[^>]*>(.*?)<\/td>/g))
    yield { anchor: id, titles: [title.trim(), id], text: text(what) };
}
