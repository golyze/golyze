// The start page of the site shows three sections of the README, taken by their
// headings. A heading that is gone fails the build, since the page would lose
// the section without a word.
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

export const readme = fileURLToPath(new URL('../README.md', import.meta.url));

function missing(what: string): never {
  throw new Error(`README.md has no ${what}, which the start page of the site shows`);
}

function section(text: string, title: string) {
  const [, rest] = text.split(`\n## ${title}\n`);
  return rest?.split(/\n## /)[0].trim() ?? missing(`section "${title}"`);
}

export function startPage() {
  const text = readFileSync(readme, 'utf8');
  const [start, path] = section(text, 'Getting started').split('\n### Adopt an analyzer\n');
  if (!path) missing('section "Adopt an analyzer"');
  return `## Why golyze?

${section(text, 'Why golyze?')}

## Installation

${section(text, 'Installation')}

## Getting started

${start.trim()}

[Adopt an analyzer, from the first look to the end](https://golyze.dev/adopt-an-analyzer)
`;
}

// A highlight is a list item that starts with its title. The page shows it as
// text, so it cannot hold a link or code.
export function highlight(title: string) {
  const items = section(readFileSync(readme, 'utf8'), 'Highlights').split(/^- /m);
  const text = items
    .find((item) => item.startsWith(`**${title}.** `))
    ?.slice(title.length + 6)
    .trim();
  if (!text || /[`[*<]/.test(text)) missing(`highlight "${title}" without Markdown in its text`);
  return { title, text };
}
