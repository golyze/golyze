<script setup lang="ts">
import { computed } from 'vue';
import { Content, onContentUpdated, useData } from 'vitepress';
import InstallExamples from './InstallExamples.vue';
import PageEnd from './PageEnd.vue';
import PageOutline from './PageOutline.vue';
import RuleFilter from './RuleFilter.vue';
import SiteHeader from './SiteHeader.vue';
import SiteMenu from './SiteMenu.vue';
import StartPage from './StartPage.vue';
import { useHashTarget } from './target.ts';
import { allPages, type ThemeConfig } from './types.ts';

const { page, theme } = useData<ThemeConfig>();
const start = computed(() => page.value.relativePath === 'index.md');
const rules = computed(() => page.value.relativePath === 'rules.md');
const ways = computed(() => page.value.relativePath === 'getting-started.md');
// The first pages of the menu have no group.
const group = computed(
  () =>
    theme.value.menu.find((g) => allPages([g]).some((p) => p.file === page.value.relativePath))?.title ??
    page.value.title,
);

// A link from outside can name a heading that is on another page now.
onContentUpdated(
  useHashTarget((target) => {
    const to = target ? undefined : theme.value.moved[page.value.relativePath + location.hash];
    if (to) location.replace(to);
  }),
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
        <PageEnd />
      </main>
      <PageOutline />
    </div>
  </div>
</template>
