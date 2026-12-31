import { ref } from 'vue';
import { load, save } from './storage';

export type Theme = 'dark' | 'light';

/** The dark or light theme, kept in this browser. Change it with applyTheme. */
export const theme = ref<Theme>(load('brassy.theme') === 'light' ? 'light' : 'dark');

export function applyTheme(next: Theme = theme.value) {
  theme.value = next;
  document.documentElement.classList.toggle('dark', next === 'dark');
  save('brassy.theme', next);
}
