<script setup lang="ts">
defineProps<{ light: string; dark: string; alt: string; width?: number; height?: number }>();
</script>

<template>
  <picture>
    <source :srcset="dark" media="(prefers-color-scheme: dark)" />
    <img :src="light" :alt="alt" :width="width" :height="height" />
  </picture>
</template>
