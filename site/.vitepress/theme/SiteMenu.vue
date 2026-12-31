<script setup lang="ts">
import { onMounted, onUnmounted, useTemplateRef } from 'vue';
import { useData } from 'vitepress';
import SiteIcon from './SiteIcon.vue';
import type { MenuPage, ThemeConfig } from './types.ts';

const { page, theme } = useData<ThemeConfig>();
const menu = useTemplateRef('menu');

// The commands show on the page of the command line and on their own.
const inside = ({ file, children }: MenuPage) =>
  [file, ...children.map((p) => p.file)].includes(page.value.relativePath);

// An open popover stays above the page when the window grows past the phone.
let wide: MediaQueryList;
function close() {
  if (menu.value?.matches(':popover-open')) menu.value.hidePopover();
}
const follow = (event: MouseEvent) => (event.target as Element).closest('a') && close();
onMounted(() => {
  wide = matchMedia('(min-width: 801px)');
  wide.addEventListener('change', close);
});
onUnmounted(() => wide.removeEventListener('change', close));
</script>

<template>
  <nav class="side" aria-label="Pages">
    <div id="menu" ref="menu" popover @click="follow">
      <template v-for="group in theme.menu" :key="group.title">
        <p v-if="group.title">{{ group.title }}</p>
        <ul>
          <li v-for="entry in group.pages" :key="entry.link">
            <a :href="entry.link" :aria-current="entry.file === page.relativePath ? 'page' : undefined">{{
              entry.text
            }}</a>
            <ul v-if="entry.children.length && inside(entry)" class="commands">
              <li v-for="{ text, link, file } in entry.children" :key="link">
                <a :href="link" :aria-current="file === page.relativePath ? 'page' : undefined">{{ text }}</a>
              </li>
            </ul>
          </li>
        </ul>
      </template>
      <p>On GitHub</p>
      <ul>
        <li v-for="{ text, link } in theme.github" :key="link">
          <a :href="link">{{ text }}<SiteIcon name="out" /></a>
        </li>
      </ul>
    </div>
  </nav>
</template>
