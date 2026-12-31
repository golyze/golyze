<script setup lang="ts">
import { computed } from 'vue';
import { useData } from 'vitepress';
import { allPages, type ThemeConfig } from './types.ts';

const { page, theme } = useData<ThemeConfig>();
const pages = computed(() => allPages(theme.value.menu));
const at = computed(() => pages.value.findIndex((p) => p.file === page.value.relativePath));
const file = computed(() => page.value.relativePath);
</script>

<template>
  <div class="end">
    <a v-if="!theme.generated.includes(file)" class="edit" :href="theme.edit + file">Edit this page on GitHub</a>
    <nav aria-label="Previous and next page">
      <a v-if="pages[at - 1]" rel="prev" :href="pages[at - 1].link"><span>Previous</span>{{ pages[at - 1].text }}</a>
      <a v-if="pages[at + 1]" rel="next" :href="pages[at + 1].link"><span>Next</span>{{ pages[at + 1].text }}</a>
    </nav>
  </div>
</template>
