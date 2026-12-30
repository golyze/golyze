<script setup lang="ts">
import { Content, useData } from 'vitepress';
import symbol from '../../../docs/brand/golyze-symbol.svg';
import symbolWhite from '../../../docs/brand/golyze-symbol-white.svg';
import wordmark from '../../../docs/brand/golyze-wordmark.svg';
import wordmarkWhite from '../../../docs/brand/golyze-wordmark-white.svg';
import AgentWindow from './AgentWindow.vue';
import BrandImage from './BrandImage.vue';
import HalftoneDots from './HalftoneDots.vue';
import InstallTabs from './InstallTabs.vue';
import SiteIcon from './SiteIcon.vue';
import type { ThemeConfig } from './types.ts';

const { theme } = useData<ThemeConfig>();
const pages: Record<string, string> = {
  'rules.md': `${theme.value.ruleCount} built-in rules, with a filter`,
  'cli.md': 'Every command and flag',
  'configuration.md': 'Levels, options and the baseline',
  'custom-rules.md': 'Write an analyzer for your repository',
};
const doors = theme.value.nav.filter(({ file }) => pages[file]);
</script>

<template>
  <main id="main">
    <section class="hero">
      <div class="intro">
        <BrandImage class="wordmark" :light="wordmark" :dark="wordmarkWhite" alt="golyze" />
        <h1>Go linter <span>for AI agents</span></h1>
        <p>Adopt analyzers gradually, then move them into go&nbsp;test.</p>
        <InstallTabs />
        <div class="actions">
          <a href="/getting-started.html">Get started</a
          ><a class="second" href="/rules.html">Browse {{ theme.ruleCount }} rules</a>
        </div>
      </div>
      <div class="scene"><HalftoneDots /><AgentWindow /></div>
    </section>

    <section class="highlights">
      <article>
        <h2>{{ theme.added.title }}</h2>
        <p>{{ theme.added.text }}</p>
        <div class="picture added">
          <div>
            <b>pay/pay.go</b><span><i></i><i></i><i></i><i></i></span><em>4 existing</em>
          </div>
          <div class="new">
            <b>session/store.go</b><span><i></i></span><em>1 new</em>
          </div>
          <p>golyze: fail: 1 error in 3 packages; new since origin/main (4 existing not shown)</p>
        </div>
      </article>
      <article>
        <h2>Accepting a single finding</h2>
        <p>A comment suppresses the findings of the exact rules it names, and can give the reason.</p>
        <pre class="picture"><code>func Receipt(id string) string {
<strong>	//golyze:ignore local/clock receipts show the wall clock</strong>
	now := time.Now()</code></pre>
      </article>
    </section>

    <div class="sections">
      <Content class="doc" />
      <section class="doors">
        <h2>Documentation</h2>
        <div>
          <a v-for="{ text, link, file } in doors" :key="link" :href="link"
            ><b>{{ text }}</b><span>{{ pages[file] }}</span></a
          >
        </div>
      </section>
      <footer>
        <BrandImage :light="symbol" :dark="symbolWhite" alt="" />
        <p>
          golyze is pre-release software. The <a :href="`${theme.repo}#roadmap`">roadmap</a> lists what does not work
          yet.
        </p>
        <ul>
          <li v-for="{ text, link } in theme.github" :key="link">
            <a :href="link">{{ text }}<SiteIcon name="out" /></a>
          </li>
        </ul>
      </footer>
    </div>
  </main>
</template>
