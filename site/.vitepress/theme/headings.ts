import { onMounted, onUnmounted, ref, watch } from 'vue';
import { onContentUpdated, useData } from 'vitepress';
import { useInstall } from './install.ts';
import type { ThemeConfig } from './types.ts';

// The last heading that has reached the place where a link to it stops, and
// its section.
export function useHeadings() {
  const heading = ref('');
  const section = ref('');
  const { install } = useInstall(useData<ThemeConfig>().theme.value.install);
  let all: HTMLElement[] = [];
  let line = 0;
  let frame = 0;

  const update = () => {
    const passed = all.filter((h) => h.checkVisibility() && h.getBoundingClientRect().top < line);
    heading.value = passed.at(-1)?.id ?? '';
    section.value = passed.findLast((h) => h.tagName === 'H2')?.id ?? '';
  };
  const schedule = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(update);
  };
  const collect = () => {
    all = [...document.querySelectorAll<HTMLElement>('.doc :is(h2, h3)[id]')];
    line = all.length ? parseFloat(getComputedStyle(all[0]).scrollMarginTop) + 30 : 0;
    schedule();
  };
  onMounted(() => {
    collect();
    addEventListener('scroll', schedule, { passive: true });
    addEventListener('resize', collect);
  });
  onContentUpdated(collect);
  // Another way to install golyze moves the headings below it without a scroll.
  watch(install, schedule);
  onUnmounted(() => {
    cancelAnimationFrame(frame);
    removeEventListener('scroll', schedule);
    removeEventListener('resize', collect);
  });
  return { heading, section };
}
