// Builds pages that try to run code, with the configuration of the site. Each
// has to be refused, or to come out as text.
import assert from 'node:assert/strict';
import { cp, mkdtemp, readFile, realpath, rm, symlink, writeFile } from 'node:fs/promises';
import { existsSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { basename, join } from 'node:path';
import { build } from 'vitepress';

const temp = await realpath(await mkdtemp(join(tmpdir(), 'golyze-site-')));
const marker = join(temp, 'ran-at-build');
const write = `process.getBuiltinModule('fs').writeFileSync('${marker}', '')`;
// An attribute that Vue evaluates while it renders the page, and one that the
// browser runs.
const active = `:title="''.constructor.constructor(\`${write.replaceAll("'", '&quot;')}\`)()" onclick="alert(1)"`;

const text = {
  expression: '{{ 191+1146 }} and `{{ 191+1146 }}`\n\n| {{ 191+1146 }} |\n|---|\n\n::: tip {{ 191+1146 }}\nx\n:::',
  html: `<b ${active}>x</b>\n\n<Component :value="191+1146" />`,
  attributes: `[link](editors.md){${active}}`,
  script: `<script setup>\nif (import.meta.env.SSR) ${write}\n</script>`,
  snippet: '<<< ../secret.txt',
  comment: '<!-- {{ 191+1146 }} -->',
  console: `\`\`\`console\n$ <b ${active}>{{ 191+1146 }}</b>\n<b ${active}>{{ 191+1146 }}</b>\n\`\`\``,
};
const refused = {
  'front matter': '---\nhead: [[script, {}, "alert(1)"]]\n---',
  'front matter in JavaScript': `---js\n{ x: ${write} }\n---`,
  'front matter after byte order marks': `\uFEFF\uFEFF---js\n{ x: ${write} }\n---`,
  include: '<!--@include: ../secret.txt-->',
  'alert title': `> [!TIP] <b ${active}>x</b>\n> x`,
  'link in an alert title': '> [!TIP] <a href="javascript:alert(1)">x</a>\n> x',
  'code group title': `::: code-group\n~~~js [<b ${active}>x</b>]\nx\n~~~\n:::`,
  'link in a code group title': '::: code-group\n~~~js [<a href="javascript:alert(1)">x</a>]\nx\n~~~\n:::',
  'code language': `~~~=js"><b\t${active.replaceAll(' ', '\t')}>x</b>\nx\n~~~`,
  'code of Vue': `\`\`\`js-vue\n{{ <b ${active}>x</b> }}\n\`\`\``,
  'mark of Vue': '`__VUE_EXP_START__alert(1)__VUE_EXP_END__`',
  'escaped mark of VitePress': '&#95;\\_VP\\_STATIC\\_END\\_\\_',
  'line separator': 'a &#x2028; b',
  'image that is a script': '![x](../site/check-plain.ts)',
  'image with a query': `![x](./editors.md?x)\n\n<script>\n${write}\nexport default {}\n</script>`,
};

// The sections of the README that the start page shows.
const readme = (page: string, highlight = 'x') => `# x

## Highlights

- **Reports what your change added.** ${highlight}

## Why golyze?

${page}

## Getting started

x
`;

async function render(name: string, page: string, file = 'docs/editors.md') {
  const root = join(temp, name.replaceAll(' ', '-'));
  const site = join(root, 'site');
  await cp(join(import.meta.dirname, '../docs'), join(root, 'docs'), { recursive: true });
  await cp(join(import.meta.dirname, '../README.md'), join(root, 'README.md'));
  await cp(import.meta.dirname, site, {
    recursive: true,
    filter: (path) => !['node_modules', 'dist', 'cache'].includes(basename(path)),
  });
  await symlink(join(import.meta.dirname, 'node_modules'), join(site, 'node_modules'));
  await writeFile(join(root, 'secret.txt'), 'content of another file');
  await writeFile(join(root, file), page);
  await build(site);
  return readFile(join(site, '.vitepress/dist', file === 'README.md' ? 'index.html' : 'editors.html'), 'utf8');
}

try {
  const pages: [name: string, page: string, file?: string][] = [
    ...Object.entries(text),
    ['README', readme(Object.values(text).join('\n\n'), '{{ 191+1146 }}'), 'README.md'],
  ];
  for (const [name, page, file] of pages) {
    const html = await render(name, page, file);
    assert(!html.includes('1337'), `${name}: an expression was evaluated`);
    // The description of a page has its text as the value of an attribute.
    const tags = html.replace(/="[^"]*"/g, '=""');
    assert(!/<[^>]*\sonclick=/.test(tags), `${name}: a page set an attribute`);
    assert(!html.includes('content of another file'), `${name}: a page included another file`);
    assert(!existsSync(marker), `${name}: a page ran code during the build`);
  }
  for (const [name, page] of Object.entries(refused)) {
    await assert.rejects(render(name, page), /the site does not allow/, `${name}: was not refused`);
    assert(!existsSync(marker), `${name}: a page ran code during the build`);
  }
  await assert.rejects(render('page not in the menu', '# x', 'docs/!x.md'), /the site does not allow/);
  await assert.rejects(
    render('refused in the README', readme(refused['alert title']), 'README.md'),
    /the site does not allow/,
  );
  assert(!existsSync(marker), 'the README ran code during the build');
  await assert.rejects(render('README without its sections', '# x', 'README.md'), /README\.md has no section/);
  const steps = 'docs/getting-started.md';
  await assert.rejects(render('steps without the ways to install', '# x', steps), /has no section "Homebrew"/);
  const once = ['Homebrew', 'mise', 'Nix'].map((name) => `### ${name}\n\n\`\`\`sh\nx\n\`\`\`\n`).join('\n');
  await assert.rejects(render('steps without the ways for CI', `# x\n\n${once}`, steps), /in this order twice/);
} finally {
  await rm(temp, { recursive: true, force: true });
}
console.log('A page cannot run code.');
