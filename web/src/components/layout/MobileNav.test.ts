import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { describe, expect, it } from 'vite-plus/test';
import { createMemoryHistory, createRouter } from 'vue-router';
import MobileNav from './MobileNav.vue';

const names = [
  'home',
  'albums',
  'artists',
  'search',
  'genres',
  'folders',
  'playlists',
  'favourites',
  'history',
  'queue',
  'devices',
  'settings',
];

async function setup(path = '/') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: names.map((name) => ({
      path: name === 'home' ? '/' : `/${name}`,
      name,
      component: { template: '<p />' },
    })),
  });
  await router.push(path);
  const w = mount(MobileNav, {
    global: { plugins: [router, createPinia()] },
    attachTo: document.body,
  });
  return { w, router };
}

describe('MobileNav', () => {
  it('keeps four sections in the bar and the rest under More', async () => {
    const { w, router } = await setup();
    const more = w.get('button[aria-controls="mobile-more"]');
    expect(w.findAll('a').map((a) => a.text())).toEqual(['Home', 'Albums', 'Artists', 'Search']);
    await more.trigger('click');
    expect(more.attributes('aria-expanded')).toBe('true');
    const panel = w.get('#mobile-more');
    expect(panel.findAll('a').map((a) => a.text())).toEqual([
      'Genres',
      'Folders',
      'Playlists',
      'Favourites',
      'History',
      'Queue',
      'Devices',
      'Settings',
    ]);
    await router.push('/history');
    await flushPromises();
    expect(w.find('#mobile-more').exists()).toBe(false);
    // More stands for the current page when it is one of its sections.
    expect(more.classes()).toContain('text-zinc-900');
    w.unmount();
  });

  it('closes on Escape', async () => {
    const { w } = await setup();
    await w.get('button[aria-controls="mobile-more"]').trigger('click');
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await flushPromises();
    expect(w.find('#mobile-more').exists()).toBe(false);
    w.unmount();
  });
});
