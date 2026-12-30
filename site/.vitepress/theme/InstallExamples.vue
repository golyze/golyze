<script setup lang="ts">
import { shallowRef } from 'vue';
import { onContentUpdated, useData } from 'vitepress';
import InstallChoice from './InstallChoice.vue';
import { useInstall } from './install.ts';
import { scrollToTarget, useHashTarget } from './target.ts';
import type { ThemeConfig } from './types.ts';

const { theme } = useData<ThemeConfig>();
const { choose } = useInstall(theme.value.install);
const places = shallowRef<HTMLElement[]>([]);

// A link to a way chooses it, since nobody can get to a heading that is hidden.
const show = useHashTarget((target) => {
  const way = target?.closest('.way');
  const named = theme.value.install.find(({ id }) => way?.classList.contains(id));
  if (!named) return;
  choose(named.id);
  scrollToTarget(target!);
});
onContentUpdated(() => {
  places.value = [...document.querySelectorAll<HTMLElement>('.ways > .choice')];
  show();
});
</script>

<template>
  <Teleport v-for="(place, i) in places" :key="i" :to="place"><InstallChoice /></Teleport>
</template>
