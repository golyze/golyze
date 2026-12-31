// The description of a page is its first paragraph, as text. Search engines and
// previews of a link show it.
export function describe(markdown: string) {
  const paragraph = markdown.split(/\n{2,}/).find((part) => /^[`[]?\.?\w/.test(part) && !part.startsWith('```')) ?? '';
  const text = paragraph
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[`*]/g, '')
    // VitePress writes the description into an attribute without escaping it.
    .replaceAll('"', "'")
    .replace(/\s+/g, ' ')
    .replace(/:$/, '.');
  if (text.length <= 200) return text;
  // Whole sentences, or else whole words.
  return text.slice(0, 200).match(/^.*[.!?](?= )/)?.[0] ?? `${text.slice(0, 199).replace(/\s\S*$/, '')}…`;
}

// The Markdown of a page with links that work next to the other pages. Those to
// files that the site does not have go to GitHub.
export function asMarkdown(markdown: string, published: ReadonlySet<string>, repo: string) {
  let code = false;
  return markdown
    .split('\n')
    .map((line) => {
      if (/^\s*```/.test(line)) code = !code;
      if (code) return line;
      return line.replace(/\]\((?!https?:|#)([^)#\s]+)(#[^)\s]*)?\)/g, (link, path: string, id = '') => {
        if (published.has(path)) return link;
        const { pathname } = new URL(path, 'file:///docs/');
        return `](${repo}/blob/main${pathname}${id})`;
      });
    })
    .join('\n');
}
