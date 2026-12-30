import { onMounted, onUnmounted, watch } from 'vue';
import { useData } from 'vitepress';

// Calls `show` with the element that the hash names, when the hash changes and
// on a click on a link to it, since a second click does not change the hash.
// The function it returns does the same for a page that is new.
export function useHashTarget(show: (target: HTMLElement | null) => unknown) {
  const { hash } = useData();
  const update = () => {
    let target: HTMLElement | null = null;
    try {
      target = document.getElementById(decodeURIComponent(hash.value.slice(1)));
    } catch {
      // The hash is not valid percent-encoding, so it names nothing.
    }
    show(target);
  };
  const again = (event: MouseEvent) => {
    const link = (event.target as Element).closest<HTMLAnchorElement>('a[href^="#"]');
    if (link?.hash === location.hash) update();
  };
  watch(hash, update);
  onMounted(() => addEventListener('click', again));
  onUnmounted(() => removeEventListener('click', again));
  return update;
}

// After VitePress, which scrolls to where the target was before.
export const scrollToTarget = (target: HTMLElement) =>
  requestAnimationFrame(() => requestAnimationFrame(() => target.scrollIntoView()));
