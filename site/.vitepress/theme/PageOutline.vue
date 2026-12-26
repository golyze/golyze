<script setup lang="ts">
import { computed } from 'vue';
import { useData } from 'vitepress';
import { useHeadings } from './headings.ts';

const { page } = useData();
const { heading } = useHeadings();
const headings = computed(() => page.value.headers.flatMap((h) => [h, ...h.children]));
</script>

<template>
  <nav class="outline" aria-label="On this page">
    <template v-if="headings.length">
      <p>On this page</p>
      <ul>
        <li v-for="{ level, title, slug } in headings" :key="slug" :class="`level-${level}`">
          <a :href="`#${slug}`" :class="{ on: slug === heading }">{{ title }}</a>
        </li>
      </ul>
    </template>
  </nav>
</template>
