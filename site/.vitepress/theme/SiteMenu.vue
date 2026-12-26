<script setup>
import { onMounted, onUnmounted, ref } from 'vue'
import { useData } from 'vitepress'
import SiteIcon from './SiteIcon.vue'
import { useHeadings } from './headings.mjs'

const { page, theme } = useData()
const { section } = useHeadings()
const menu = ref()

// An open popover stays above the page when the window grows past the phone.
let wide
const close = () => menu.value?.matches(':popover-open') && menu.value.hidePopover()
onMounted(() => {
  wide = matchMedia('(min-width: 801px)')
  wide.addEventListener('change', close)
})
onUnmounted(() => wide.removeEventListener('change', close))
</script>

<template>
  <nav class="side" aria-label="Pages">
    <div id="menu" ref="menu" popover @click="$event.target.closest('a') && close()">
      <template v-for="group in theme.menu" :key="group.title">
        <p v-if="group.title">{{ group.title }}</p>
        <ul>
          <li v-for="{ text, link, file, children } in group.pages" :key="link">
            <a :href="link" :aria-current="file === page.relativePath ? 'page' : undefined">{{ text }}</a>
            <ul v-if="children && file === page.relativePath" class="commands">
              <li v-for="child in children" :key="child.id"><a :href="`${link}#${child.id}`" :class="{ on: child.id === section }">{{ child.text }}</a></li>
            </ul>
          </li>
        </ul>
      </template>
      <p>On GitHub</p>
      <ul>
        <li v-for="{ text, link } in theme.github" :key="link"><a :href="link">{{ text }}<SiteIcon name="out" /></a></li>
      </ul>
    </div>
  </nav>
</template>
