<script setup>
defineProps({ light: String, dark: String, alt: String, width: Number, height: Number })
</script>

<template>
  <picture>
    <source :srcset="dark" media="(prefers-color-scheme: dark)">
    <img :src="light" :alt="alt" :width="width" :height="height">
  </picture>
</template>
