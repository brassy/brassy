import { load, save } from './storage';

export type Theme = 'dark' | 'light';

export function currentTheme(): Theme {
  return load('musicd.theme') === 'light' ? 'light' : 'dark';
}

export function applyTheme(theme: Theme = currentTheme()) {
  document.documentElement.classList.toggle('dark', theme === 'dark');
  save('musicd.theme', theme);
}
