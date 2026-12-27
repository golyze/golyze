<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, shallowRef, watch } from 'vue';
import { onContentUpdated, useData } from 'vitepress';
import SiteIcon from './SiteIcon.vue';

const { hash } = useData();
interface Row {
  row: HTMLTableRowElement;
  table: HTMLTableElement;
  heading: HTMLElement;
  linter: string;
  text: string;
  recommended: boolean;
  modern: boolean;
  fix: boolean;
}
const place = shallowRef<HTMLElement | null>(null);
const rows = shallowRef<Row[]>([]);
const initial = { text: '', linter: 'All', recommended: false, modern: false, fix: false };
const filter = reactive({ ...initial });
const shown = ref(0);

// The linters with a table of their own, in the order of the page.
const linters = computed(() => {
  const own = [...new Set(rows.value.map((r) => r.linter))];
  const counts = own.map((l): [string, number] => [l, rows.value.filter((r) => r.linter === l).length]);
  return [
    ['All', rows.value.length] as const,
    ...counts.sort(([a], [b]) => Number(a === 'Others') - Number(b === 'Others')),
  ];
});

onContentUpdated(() => {
  place.value = document.getElementById('rule-filter');
  rows.value = [...document.querySelectorAll<HTMLTableRowElement>('.rules tbody tr')].map((row) => {
    const table = row.closest('table')!;
    const heading = table.previousElementSibling as HTMLElement;
    const linter = row.id.split('/')[0];
    const [, what, preset, fix] = row.cells;
    return {
      row,
      table,
      heading,
      linter: heading.id === linter ? linter : 'Others',
      text: `${row.id} ${what.textContent}`.toLowerCase(),
      recommended: preset.textContent!.startsWith('recommended'),
      modern: preset.textContent === 'modern',
      fix: fix.textContent !== '',
    };
  });
});

watch(
  [filter, rows],
  () => {
    const words = filter.text.toLowerCase().split(/\s+/);
    const visible = new Set<HTMLTableElement>();
    shown.value = 0;
    for (const r of rows.value) {
      const match =
        words.every((w) => r.text.includes(w)) &&
        (filter.linter === 'All' || filter.linter === r.linter) &&
        // Both ticked show the rules of either preset.
        ((!filter.recommended && !filter.modern) ||
          (filter.recommended && r.recommended) ||
          (filter.modern && r.modern)) &&
        (!filter.fix || r.fix);
      r.row.hidden = !match;
      if (!match) continue;
      visible.add(r.table);
      shown.value++;
    }
    for (const { table, heading } of rows.value) table.hidden = heading.hidden = !visible.has(table);
  },
  { flush: 'sync' },
);

// A link to a rule or a linter shows it, whatever the filter hides, below the
// filter that stays at the top.
async function show() {
  let target: HTMLElement | null = null;
  try {
    target = document.getElementById(decodeURIComponent(hash.value.slice(1)));
  } catch {
    // The hash is not valid percent-encoding, so it names nothing.
  }
  for (const { row } of rows.value) row.classList.toggle('target', row === target);
  if (!target?.matches('.rules tr, .rules h2')) return;
  if (target.hidden) Object.assign(filter, initial);
  await nextTick();
  requestAnimationFrame(() => requestAnimationFrame(() => target.scrollIntoView()));
}
watch([hash, rows], show, { immediate: true });

// A second click on the same link does not change the hash.
const again = (event: MouseEvent) => {
  const link = (event.target as Element).closest<HTMLAnchorElement>('a[href^="#"]');
  if (link?.hash === location.hash) show();
};
onMounted(() => addEventListener('click', again));
onUnmounted(() => removeEventListener('click', again));

const count = computed(() =>
  shown.value === rows.value.length ? '' : shown.value ? `${shown.value} rules` : 'No rule matches',
);
</script>

<template>
  <Teleport v-if="place" :to="place">
    <form role="search" aria-label="Filter the rules" @submit.prevent>
      <label class="field"
        ><SiteIcon name="search" /><input
          v-model="filter.text"
          type="search"
          placeholder="Filter rules"
          aria-label="Filter by ID or text"
          autocomplete="off"
      /></label>
      <div class="ticks">
        <label><input v-model="filter.recommended" type="checkbox" /><span>Recommended</span></label>
        <label><input v-model="filter.modern" type="checkbox" /><span>Modern</span></label>
        <label><input v-model="filter.fix" type="checkbox" /><span>Has a fix</span></label>
      </div>
      <div class="linters" role="group" aria-label="Linter">
        <label v-for="[name, n] in linters" :key="name"
          ><input v-model="filter.linter" type="radio" name="linter" :value="name" /><span
            >{{ name }}<i>{{ n }}</i></span
          ></label
        >
      </div>
      <output>{{ count }}</output>
    </form>
  </Teleport>
</template>
