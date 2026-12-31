import { describe, expect, it } from 'vite-plus/test';
import { watchEffect } from 'vue';
import { applyTheme, theme, type Theme } from './theme';

describe('applyTheme', () => {
  it('changes the shared theme and saves it', () => {
    const seen: Theme[] = [];
    const stop = watchEffect(() => seen.push(theme.value), { flush: 'sync' });
    for (const next of ['light', 'dark'] as const) {
      applyTheme(next);
      expect(document.documentElement.classList.contains('dark')).toBe(next === 'dark');
      expect(localStorage.getItem('brassy.theme')).toBe(next);
    }
    stop();
    expect(seen).toEqual(['dark', 'light', 'dark']);
  });
});
