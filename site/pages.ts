// The description of a page is its first paragraph, as text. Search engines and
// previews of a link show it.
export function describe(markdown: string) {
  const paragraph = markdown.split(/\n{2,}/).find((part) => /^[`[]?\w/.test(part) && !part.startsWith('```')) ?? '';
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
