export interface MenuPage {
  text: string;
  file: string;
  link: string;
  children?: { text: string; id: string }[];
}

export interface MenuGroup {
  title?: string;
  pages: MenuPage[];
}

export interface ThemeConfig {
  repo: string;
  menu: MenuGroup[];
  nav: MenuPage[];
  github: { text: string; link: string }[];
  ruleCount: number;
  added: { title: string; text: string };
}

// Vue 3.5 does not know the attributes of the Popover API.
declare module 'vue' {
  interface HTMLAttributes {
    popover?: boolean | 'auto' | 'manual';
  }
  interface ButtonHTMLAttributes {
    popovertarget?: string;
  }
}
