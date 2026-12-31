export interface MenuPage {
  text: string;
  file: string;
  link: string;
  children: MenuPage[];
}

export interface MenuGroup {
  title?: string;
  pages: MenuPage[];
}

// A way to install golyze. The ID is its class on the pages.
export interface InstallWay {
  id: string;
  name: string;
  command: string;
}

export interface ThemeConfig {
  repo: string;
  menu: MenuGroup[];
  // The new links of headings that moved, by their old page and anchor.
  moved: Record<string, string>;
  // Where to edit a page on GitHub, and the pages that nobody edits by hand.
  edit: string;
  generated: string[];
  nav: MenuPage[];
  install: InstallWay[];
  github: { text: string; link: string }[];
  ruleCount: number;
  added: { title: string; text: string };
}

// The pages in the order of the menu.
export const allPages = (menu: MenuGroup[]) => menu.flatMap((g) => g.pages.flatMap((p) => [p, ...p.children]));

// Vue 3.5 does not know the attributes of the Popover API.
declare module 'vue' {
  interface HTMLAttributes {
    popover?: boolean | 'auto' | 'manual';
  }
  interface ButtonHTMLAttributes {
    popovertarget?: string;
  }
}
