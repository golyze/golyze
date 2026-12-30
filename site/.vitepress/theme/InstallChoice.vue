<script setup lang="ts">
import { useData } from 'vitepress';
import { useInstall } from './install.ts';
import type { ThemeConfig } from './types.ts';

const { theme } = useData<ThemeConfig>();
const { install, choose } = useInstall(theme.value.install);

// The examples above the button can get longer or shorter. The button stays
// where it is.
function pick(event: MouseEvent, id: string) {
  const button = event.currentTarget as HTMLElement;
  const { top } = button.getBoundingClientRect();
  choose(id);
  scrollBy(0, button.getBoundingClientRect().top - top);
}
</script>

<template>
  <div class="tools" role="group" aria-label="Install with">
    <button
      v-for="{ id, name } in theme.install"
      :key="id"
      type="button"
      :aria-pressed="install === id"
      @click="pick($event, id)"
    >
      {{ name }}
    </button>
    <slot />
  </div>
</template>
