import type { MarkdownOptions } from 'vitepress';

type Transformer = NonNullable<MarkdownOptions['codeTransformers']>[number];
type Code = Parameters<NonNullable<Transformer['code']>>[0];

const text = (value: string) => ({ type: 'text' as const, value });
const span = (name: string, children: Code['children']): Code['children'][number] => ({
  type: 'element',
  tagName: 'span',
  properties: { class: name },
  children,
});

// Tells the commands of a console block from the prompt and the output. The
// copy button of VitePress leaves out what has the class vp-copy-ignore, so a
// line break is in the output unless it stands between two commands.
export const consoleCommands: Transformer = {
  name: 'commands',
  code(code) {
    if (this.options.lang !== 'console') return;
    const lines = this.source.split('\n');
    const first = lines.findIndex((line) => line.startsWith('$ '));
    if (first === -1) return;
    code.children = lines.flatMap((line, i) => {
      const end = i === 0 ? '' : '\n';
      if (!line.startsWith('$ ')) return [span('console-output vp-copy-ignore', [text(end + line)])];
      const prompt = i > first ? '$ ' : `${end}$ `;
      return [
        ...(i > first ? [text(end)] : []),
        span('console-output vp-copy-ignore', [text(prompt)]),
        span('console-command', [text(line.slice(2))]),
      ];
    });
  },
};
