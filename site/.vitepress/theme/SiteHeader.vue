<script setup lang="ts">
import { onMounted, onUnmounted, ref, useTemplateRef } from 'vue';
import { useData } from 'vitepress';
import icon from '../../../docs/brand/golyze-icon.svg';
import iconDark from '../../../docs/brand/golyze-icon-dark.svg';
import BrandImage from './BrandImage.vue';
import SearchDialog from './SearchDialog.vue';
import SiteIcon from './SiteIcon.vue';
import type { ThemeConfig } from './types.ts';

const { page, theme } = useData<ThemeConfig>();
const search = useTemplateRef('search');
const key = ref('⌘K');

function open(event: KeyboardEvent) {
  const typing = /^(?:INPUT|TEXTAREA)$/.test(document.activeElement?.tagName ?? '');
  if (!(event.key === 'k' && (event.metaKey || event.ctrlKey)) && !(event.key === '/' && !typing)) return;
  event.preventDefault();
  search.value!.open();
}
onMounted(() => {
  if (!/Mac|iP(?:hone|ad)/.test(navigator.platform)) key.value = 'Ctrl K';
  addEventListener('keydown', open);
});
onUnmounted(() => removeEventListener('keydown', open));
</script>

<template>
  <header class="top">
    <button class="burger" type="button" popovertarget="menu" aria-label="Menu"><i></i><i></i></button>
    <a class="brand" href="/"><BrandImage :light="icon" :dark="iconDark" alt="golyze" :width="34" :height="34" /></a>
    <nav aria-label="Main">
      <a
        v-for="{ text, link, file } in theme.nav"
        :key="link"
        :href="link"
        :aria-current="file === page.relativePath ? 'page' : undefined"
        >{{ text }}</a
      >
    </nav>
    <button class="find" type="button" aria-label="Search" @click="search!.open()">
      <SiteIcon name="search" /><span>Search</span><kbd>{{ key }}</kbd>
    </button>
    <a class="github" :href="theme.repo" aria-label="golyze on GitHub">
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path
          d="M8 0C3.58 0 0 3.58 0 8c0 3.54 2.29 6.53 5.47 7.59.400.07.550-.17.550-.38 0-.19-.01-.82-.01-1.49-2.01.370-2.53-.49-2.69-.94-.09-.23-.48-.94-.82-1.13-.28-.15-.68-.52-.01-.53.630-.01 1.08.580 1.23.820.72 1.21 1.87.870 2.33.660.07-.52.280-.87.510-1.07-1.78-.2-3.64-.89-3.64-3.95 0-.87.310-1.59.820-2.15-.08-.2-.36-1.02.080-2.12 0 0 .67-.21 2.2.820a7.6 7.6 0 0 1 4 0c1.53-1.04 2.2-.82 2.2-.82.440 1.1.160 1.92.080 2.12.510.56.820 1.27.820 2.15 0 3.07-1.87 3.75-3.65 3.95.290.25.540.73.540 1.48 0 1.07-.01 1.93-.01 2.2 0 .21.150.46.550.38A8 8 0 0 0 16 8c0-4.42-3.58-8-8-8Z"
        />
      </svg>
    </a>
  </header>
  <SearchDialog ref="search" />
</template>
