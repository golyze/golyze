<script setup>
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, shallowRef, watch } from 'vue'
import { onContentUpdated, useData } from 'vitepress'
import SiteIcon from './SiteIcon.vue'

const { hash } = useData()
const place = shallowRef()
const rows = shallowRef([])
const initial = { text: '', linter: 'All', recommended: false, fix: false }
const filter = reactive({ ...initial })
const shown = ref(0)

// The linters with a table of their own, in the order of the page.
const linters = computed(() => {
  const own = [...new Set(rows.value.map(r => r.linter))]
  return [['All', rows.value.length], ...own.map(l => [l, rows.value.filter(r => r.linter === l).length]).sort(([a], [b]) => (a === 'Others') - (b === 'Others'))]
})

onContentUpdated(() => {
  place.value = document.getElementById('rule-filter')
  rows.value = [...document.querySelectorAll('.rules tbody tr')].map(row => {
    const table = row.closest('table')
    const heading = table.previousElementSibling
    const [linter] = row.id.split('/')
    const [, , recommended, fix] = row.cells
    return {
      row, table, heading,
      linter: heading.id === linter ? linter : 'Others',
      text: `${row.id} ${row.cells[1].textContent}`.toLowerCase(),
      recommended: recommended.textContent !== '', fix: fix.textContent !== '',
    }
  })
})

watch([filter, rows], () => {
  const words = filter.text.toLowerCase().split(/\s+/)
  const visible = new Set()
  shown.value = 0
  for (const r of rows.value) {
    const match = words.every(w => r.text.includes(w)) && (filter.linter === 'All' || filter.linter === r.linter)
      && (!filter.recommended || r.recommended) && (!filter.fix || r.fix)
    r.row.hidden = !match
    if (!match) continue
    visible.add(r.table)
    shown.value++
  }
  for (const { table, heading } of rows.value) table.hidden = heading.hidden = !visible.has(table)
}, { flush: 'sync' })

// A link to a rule or a linter shows it, whatever the filter hides, below the
// filter that stays at the top.
async function show() {
  let target
  try {
    target = document.getElementById(decodeURIComponent(hash.value.slice(1)))
  } catch {}
  for (const { row } of rows.value) row.classList.toggle('target', row === target)
  if (!target?.matches('.rules tr, .rules h2')) return
  if (target.hidden) Object.assign(filter, initial)
  await nextTick()
  requestAnimationFrame(() => requestAnimationFrame(() => target.scrollIntoView()))
}
watch([hash, rows], show, { immediate: true })

// A second click on the same link does not change the hash.
const again = event => event.target.closest('a[href^="#"]')?.hash === location.hash && show()
onMounted(() => addEventListener('click', again))
onUnmounted(() => removeEventListener('click', again))

const count = computed(() => shown.value === rows.value.length ? '' : shown.value ? `${shown.value} rules` : 'No rule matches')
</script>

<template>
  <Teleport v-if="place" :to="place">
    <form role="search" aria-label="Filter the rules" @submit.prevent>
      <label class="field"><SiteIcon name="search" /><input v-model="filter.text" type="search" placeholder="Filter rules" aria-label="Filter by ID or text" autocomplete="off"></label>
      <div class="ticks">
        <label><input v-model="filter.recommended" type="checkbox"><span>Recommended</span></label>
        <label><input v-model="filter.fix" type="checkbox"><span>Has a fix</span></label>
      </div>
      <div class="linters" role="group" aria-label="Linter">
        <label v-for="[name, n] in linters" :key="name"><input v-model="filter.linter" type="radio" name="linter" :value="name"><span>{{ name }}<i>{{ n }}</i></span></label>
      </div>
      <output>{{ count }}</output>
    </form>
  </Teleport>
</template>
