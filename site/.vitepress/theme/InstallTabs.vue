<script setup lang="ts">
import { ref } from 'vue';
import SiteIcon from './SiteIcon.vue';

const tools = [
  ['Homebrew', 'brew install golyze/tap/golyze'],
  ['mise', 'mise use github:golyze/golyze'],
  ['Nix', 'nix profile add github:golyze/golyze/nix'],
];
const command = ref(tools[0][1]);
const result = ref('');
let timer: number;

async function copy() {
  try {
    await navigator.clipboard.writeText(command.value);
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
    <div class="tools" role="group" aria-label="Install with">
      <button
        v-for="[name, text] in tools"
        :key="name"
        type="button"
        :aria-pressed="command === text"
        @click="command = text"
      >
        {{ name }}
      </button>
      <span role="status">{{ result }}</span>
    </div>
    <div class="command">
      <code>{{ command }}</code>
      <button type="button" aria-label="Copy the command" @click="copy">
        <SiteIcon :name="result === 'Copied' ? 'done' : 'copy'" />
      </button>
    </div>
  </div>
</template>
