// The ways to install golyze. docs/getting-started.md has a heading with an
// example for each of them, in the installation and in the workflow for CI. The
// site shows one of them at a time.
import { readFileSync } from 'node:fs';
import type { MarkdownRenderer } from 'vitepress';
import type { PageState } from './plain.ts';
import type { InstallWay } from './.vitepress/theme/types.ts';

const page = 'getting-started.md';
const names = ['Homebrew', 'mise', 'Nix'];
const id = (name: string) => name.toLowerCase();

// The command of each way, which is the first example below its heading.
export function installWays(docs: string): InstallWay[] {
  const text = readFileSync(docs + page, 'utf8');
  return names.map((name) => {
    const command = text.split(`\n### ${name}\n\n\`\`\`sh\n`)[1]?.split('\n```')[0];
    if (!command || command.includes('\n'))
      throw new Error(`docs/${page} has no section "${name}" that starts with one command, which the start page shows`);
    return { id: id(name), name, command };
  });
}

// Wraps the sections of the ways, and leaves a place above them for the buttons.
export function installExamples(md: MarkdownRenderer) {
  md.core.ruler.push('install-examples', ({ tokens, env, Token }: PageState) => {
    if (env.relativePath !== page) return;
    const headings = tokens.flatMap((t, i) => (t.type === 'heading_open' && t.level === 0 ? [i] : []));
    const titles = headings.map((i) => tokens[i + 1].content);
    const groups = titles.flatMap((title, i) => (title === names[0] ? [i] : []));
    if (
      groups.length !== 2 ||
      titles.filter((title) => names.includes(title)).length !== 2 * names.length ||
      groups.some((at) => names.some((name, i) => titles[at + i] !== name))
    )
      throw new Error(`docs/${page} needs the sections ${names.join(', ')} in this order twice, to install and for CI`);
    const open = (name: string) => {
      const token = new Token('install_open', 'div', 1);
      token.attrSet('class', name);
      return token;
    };
    const close = () => new Token('install_close', 'div', -1);
    // From the end, since each one moves what comes after it.
    for (const at of groups.toReversed()) {
      tokens.splice(headings[at + names.length] ?? tokens.length, 0, close(), close());
      for (let i = names.length - 1; i > 0; i--)
        tokens.splice(headings[at + i], 0, close(), open(`way ${id(names[i])}`));
      tokens.splice(headings[at], 0, open('ways'), open('choice'), close(), open(`way ${id(names[0])}`));
    }
  });
}
