import { onMounted, ref } from 'vue';

// The way to install golyze whose examples the pages show. The attribute of
// the root decides what is visible (see base.css), and a script in the head
// sets it before the first paint, so that no text moves when Vue starts.
const key = 'install';
export const restoreInstall = `try{document.documentElement.dataset.install=localStorage.getItem('${key}')??''}catch{}`;

const install = ref('');

export function useInstall(ways: { id: string }[]) {
  install.value ||= ways[0].id;
  onMounted(() => {
    const saved = document.documentElement.dataset.install;
    if (ways.some(({ id }) => id === saved)) install.value = saved!;
  });
  return { install, choose };
}

function choose(id: string) {
  install.value = document.documentElement.dataset.install = id;
  try {
    localStorage.setItem(key, id);
  } catch {
    // Without storage, the choice lasts until the page is closed.
  }
}
