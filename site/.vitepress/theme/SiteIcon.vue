<script setup lang="ts">
const paths = {
  search: 'M7 12A5 5 0 1 0 7 2a5 5 0 0 0 0 10Zm3.7-1.3 3.6 3.6',
  copy: 'M7.5 5.5H12a2 2 0 0 1 2 2V12a2 2 0 0 1-2 2H7.5a2 2 0 0 1-2-2V7.5a2 2 0 0 1 2-2ZM10.5 3.3A1.7 1.7 0 0 0 8.8 2H3.7A1.7 1.7 0 0 0 2 3.7v5.1c0 .8.500 1.4 1.3 1.7',
  done: 'm3 8.6 3.3 3.3L13 5',
  out: 'M5 11 11 5M6 5h5v5',
  send: 'M8 13V3M3.5 7.5 8 3l4.5 4.5',
};
defineProps<{ name: keyof typeof paths }>();
</script>

<template>
  <svg :class="`icon icon-${name}`" viewBox="0 0 16 16" aria-hidden="true"><path :d="paths[name]" /></svg>
</template>
