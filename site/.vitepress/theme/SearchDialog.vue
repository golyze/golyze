<script setup lang="ts">
import type MiniSearch from 'minisearch';
import { nextTick, ref, shallowRef, useTemplateRef } from 'vue';
import { useData } from 'vitepress';
import SiteIcon from './SiteIcon.vue';
import type { ThemeConfig } from './types.ts';

const { theme } = useData<ThemeConfig>();
const dialog = useTemplateRef('dialog');
const input = useTemplateRef('input');
const query = ref('');
const results = shallowRef<{ id: string; title: string; page?: string; parts: string[] }[]>([]);
let index: MiniSearch | undefined;

// The index holds the HTML of the pages without its tags.
const characters: Record<string, string> = {
  '&lt;': '<',
  '&gt;': '>',
  '&quot;': '"',
  '&#39;': "'",
  '&#123;': '{',
  '&amp;': '&',
};
const plain = (text: string) =>
  text
    .replace(/&(?:lt|gt|quot|amp|#39|#123);/g, (c) => characters[c])
    .replace(/\s+/g, ' ')
    .trim();

// The part of a text around the first match, cut into what is marked and not.
function excerpt(text: string, terms: string[]) {
  const at = Math.max(0, Math.min(...terms.map((t) => text.toLowerCase().indexOf(t)).filter((i) => i >= 0)));
  const from = Number.isFinite(at) && at > 50 ? at - 40 : 0;
  const part = (from ? '…' : '') + text.slice(from, from + 130);
  const words = terms.map((t) => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  return part.split(new RegExp(`(${words.join('|')})`, 'i'));
}

async function load() {
  const [{ default: Index }, { default: indexes }] = await Promise.all([
    import('minisearch'),
    import('@localSearchIndex'),
  ]);
  const { default: json } = await indexes.root();
  index = Index.loadJSON(json, { fields: ['title', 'titles', 'text'], storeFields: ['title', 'titles', 'text'] });
  find();
}

// A typo in a word still finds it. A rule such as SA4006 differs from the next
// one by a single digit.
const fuzzy = (term: string) => term.length > 4 && !/\d/.test(term) && 0.2;

function find() {
  const found =
    index?.search(query.value, { prefix: true, fuzzy, combineWith: 'AND', boost: { title: 4, text: 2, titles: 1 } }) ??
    [];
  results.value = found.slice(0, 30).map(({ id, title, text, terms }) => {
    const [path, anchor] = id.split('#');
    const page = theme.value.menu.flatMap((g) => g.pages).find((p) => p.link === path);
    return {
      id,
      title: plain(title),
      page: anchor?.includes('/') ? 'Rule' : page?.text,
      parts: excerpt(plain(text), terms),
    };
  });
}

function move(step: number) {
  const links = [...dialog.value!.querySelectorAll<HTMLAnchorElement>('li a')];
  const next = links.indexOf(document.activeElement as HTMLAnchorElement) + step;
  if (next < 0) input.value!.focus();
  else links[Math.min(next, links.length - 1)]?.focus();
}

// The first result, unless a result has the focus and follows its own link.
const go = () => dialog.value!.querySelector<HTMLAnchorElement>('li a')?.click();

function close(event: MouseEvent) {
  const target = event.target as Element;
  if (target === dialog.value || target.closest('a')) dialog.value!.close();
}

defineExpose({
  async open() {
    if (dialog.value!.open) return;
    dialog.value!.showModal();
    if (!index) load();
    await nextTick();
    input.value!.select();
  },
});
</script>

<template>
  <dialog
    ref="dialog"
    class="search"
    aria-label="Search"
    @click="close"
    @keydown.down.prevent="move(1)"
    @keydown.up.prevent="move(-1)"
  >
    <form role="search" @submit.prevent="go">
      <SiteIcon name="search" />
      <input
        ref="input"
        v-model="query"
        type="search"
        placeholder="Search rules, commands and settings"
        aria-label="Search"
        autocomplete="off"
        @input="find"
      />
      <kbd>esc</kbd>
    </form>
    <ul v-if="results.length">
      <li v-for="{ id, title, page, parts } in results" :key="id">
        <a :href="id"
          ><b>{{ title }}</b><i>{{ page }}</i
          ><small
            ><template v-for="(part, i) in parts" :key="i"
              ><mark v-if="i % 2">{{ part }}</mark><template v-else>{{ part }}</template></template
            ></small
          ></a
        >
      </li>
    </ul>
    <p role="status">{{ results.length ? '' : query.trim() ? 'Nothing found' : 'Try SA4006, baseline or --new' }}</p>
  </dialog>
</template>
