// VitePress compiles the HTML of a page as a Vue template, runs JavaScript in
// front matter, and copies parts of the Markdown into the HTML unescaped. A
// page could therefore run code during the build and in the browser. These
// checks fail the build instead.
import { relative } from 'node:path';
import type { MarkdownEnv, MarkdownRenderer, Plugin } from 'vitepress';

// VitePress passes a MarkdownEnv where the types of markdown-it have any.
type CoreRule = Parameters<MarkdownRenderer['core']['ruler']['push']>[1];
export type PageState = Omit<Parameters<CoreRule>[0], 'env'> & { env: MarkdownEnv };

function refuse(page: string, what: string): never {
  throw new Error(`docs/${page} has ${what}, which the site does not allow`);
}

// Sees the pages that are built and the text that VitePress gets, whatever a
// file is called and whatever Vite removes from its start.
export const plainPages = (docs: string, published: Set<string>): Plugin => ({
  name: 'plain-pages',
  enforce: 'pre',
  transform(source, id) {
    const page = relative(docs, id);
    if (!id.endsWith('.md')) return;
    if (!published.has(page)) throw new Error(`docs/${page} is not in the menu, so the site does not allow it`);
    checkSource(page, source);
  },
});

export function checkSource(page: string, source: string) {
  if (/^\uFEFF*---/.test(source)) refuse(page, 'front matter');
  if (/@include|__VP_/.test(source)) refuse(page, '@include or __VP_');
}

// The index of the search reads the pages without Vite.
const engine = () => {
  throw new Error('a page has JavaScript in its front matter, which the site does not allow');
};
export const frontmatter = { grayMatterOptions: { engines: { js: engine, javascript: engine } } };

export function plainMarkdown(md: MarkdownRenderer) {
  md.block.ruler.disable('snippet');
  md.core.ruler.push('plain', ({ tokens, env }: PageState) => {
    for (const token of tokens.flatMap((t) => [t, ...(t.children ?? [])])) {
      // The two texts that VitePress does not escape.
      if (token.type === 'fence' && !/^(?!.*-vue)[\w+#.-]*$/.test(token.info.trim()))
        refuse(env.relativePath, `more than a language after a code fence (${token.info})`);
      if (token.type === 'github_alert_open') {
        const { title } = token.meta as { title: string };
        if (/[^\w ]/.test(title)) refuse(env.relativePath, `a title of an alert (${title})`);
      }
      // Vite loads a file whose URL has a query as code.
      if (
        token.type === 'image' &&
        !/^(?:https:\/\/|[\w./-]+\.(?:png|svg|jpe?g|gif|webp|avif)$)/.test(token.attrGet('src') ?? '')
      )
        refuse(env.relativePath, `an image with a special URL (${token.attrGet('src')})`);
    }
  });
  const render = md.renderer.render.bind(md.renderer);
  md.renderer.render = (tokens, options, env: MarkdownEnv) =>
    checkTags(env?.relativePath, render(tokens, options, env));
}

const tags =
  'a|blockquote|br|button|code|del|details|div|em|h[1-6]|hr|img|input|label|li|ol|p|pre|s|span|strong|summary|table|tbody|td|th|thead|tr|ul';
const attributes =
  'alt|aria-label|checked|class|data-title|disabled|for|height|href|id|name|rel|src|start|style|tabindex|target|title|type|v-pre|width';
const tag = new RegExp(`</?(?:${tags})(?: (?:${attributes})(?:="[^"<>]*")?)* ?/?>`, 'y');

// In case VitePress leaves another text unescaped: every `<` has to start a tag
// with nothing but static attributes. `{{` would start an expression. Vue, Vite
// and VitePress replace marks such as __VUE_EXP_START__ in the code of the built
// page, also when they come from its text, and miss some across U+2028. A
// reference such as &#95; would hide them.
function checkTags(page: string, html: string) {
  const mark = html.match(
    /__v(?:ue|p|ite)_|[\u2028\u2029]|&(?:lowbar|UnderBar)|&#(?!(?:x3C|x26|x27|x22|39|123);).{0,8}/i,
  );
  if (mark) refuse(page, `the text ${JSON.stringify(mark[0])}`);
  for (let i = html.indexOf('<'); i !== -1; i = html.indexOf('<', tag.lastIndex)) {
    tag.lastIndex = i;
    if (!tag.test(html)) refuse(page, `HTML (${html.slice(i, i + 120)})`);
  }
  return html.replaceAll('{{', '&#123;&#123;');
}
