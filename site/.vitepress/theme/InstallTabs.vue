<script setup lang="ts">
import { ref } from 'vue';
import { useData } from 'vitepress';
import InstallChoice from './InstallChoice.vue';
import SiteIcon from './SiteIcon.vue';
import { useInstall } from './install.ts';
import type { ThemeConfig } from './types.ts';

const { theme } = useData<ThemeConfig>();
const { install } = useInstall(theme.value.install);
const result = ref('');
let timer: number;

async function copy() {
  try {
    await navigator.clipboard.writeText(theme.value.install.find(({ id }) => id === install.value)!.command);
    result.value = 'Copied';
  } catch {
    result.value = 'Copy failed';
  }
  clearTimeout(timer);
  timer = window.setTimeout(() => {
    result.value = '';
  }, 2000);
}
</script>

<template>
  <div class="install">
    <InstallChoice><span role="status">{{ result }}</span></InstallChoice>
    <div class="command">
      <code v-for="{ id, command } in theme.install" :key="id" class="way" :class="id">{{ command }}</code>
      <button type="button" aria-label="Copy the command" @click="copy">
        <SiteIcon :name="result === 'Copied' ? 'done' : 'copy'" />
      </button>
    </div>
  </div>
</template>
