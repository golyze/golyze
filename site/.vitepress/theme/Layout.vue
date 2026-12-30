<script setup lang="ts">
import { computed } from 'vue';
import { Content, useData } from 'vitepress';
import InstallExamples from './InstallExamples.vue';
import PageOutline from './PageOutline.vue';
import RuleFilter from './RuleFilter.vue';
import SiteHeader from './SiteHeader.vue';
import SiteMenu from './SiteMenu.vue';
import StartPage from './StartPage.vue';
import type { ThemeConfig } from './types.ts';

const { page, theme } = useData<ThemeConfig>();
const start = computed(() => page.value.relativePath === 'index.md');
const rules = computed(() => page.value.relativePath === 'rules.md');
const ways = computed(() => page.value.relativePath === 'getting-started.md');
// The first pages of the menu have no group.
const group = computed(
  () =>
    theme.value.menu.find((g) => g.pages.some((p) => p.file === page.value.relativePath))?.title ?? page.value.title,
);
</script>

<template>
  <div :class="{ start, rules }">
    <a class="skip" href="#main">Skip to the content</a>
    <SiteHeader />
    <main v-if="page.isNotFound" id="main" class="doc missing">
      <h1>Page not found</h1>
      <p><a href="/">Go to the overview</a></p>
    </main>
    <template v-else-if="start">
      <SiteMenu />
      <StartPage />
    </template>
    <div v-else class="columns">
      <SiteMenu />
      <main id="main">
        <p class="crumb"><a href="/">golyze</a><i aria-hidden="true">/</i><span>{{ group }}</span></p>
        <Content class="doc" />
        <RuleFilter v-if="rules" />
        <InstallExamples v-if="ways" />
      </main>
      <PageOutline />
    </div>
  </div>
</template>
