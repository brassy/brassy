import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { createRouter, createWebHistory } from 'vue-router';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import HistoryButtons from './HistoryButtons.vue';

const popped = () => new Promise((r) => setTimeout(r, 0));

async function setup() {
  setActivePinia(createPinia());
  const router = createRouter({
    history: createWebHistory(),
    routes: [
      { path: '/', name: 'home', component: { template: '<p />' } },
      { path: '/albums', name: 'albums', component: { template: '<p />' } },
      { path: '/spotify', name: 'spotify', component: { template: '<p />' } },
    ],
  });
  await router.push('/');
  const wrapper = mount(HistoryButtons, { global: { plugins: [router] } });
  const back = () => wrapper.get('[data-testid="history-back"]');
  const forward = () => wrapper.get('[data-testid="history-forward"]');
  return { router, wrapper, back, forward };
}

afterEach(() => useSpotifyBrowse().clear());

describe('HistoryButtons', () => {
  it('goes back and forward through the pages visited', async () => {
    const { router, wrapper, back, forward } = await setup();
    await router.push('/albums');
    expect(back().attributes('disabled')).toBeUndefined();
    expect(forward().attributes('disabled')).toBeDefined();
    await back().trigger('click');
    await popped();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe('/');
    expect(forward().attributes('disabled')).toBeUndefined();
    await forward().trigger('click');
    await popped();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe('/albums');
    wrapper.unmount();
  });

  it('closes an album opened on the Spotify page before leaving it', async () => {
    const { router, wrapper, back } = await setup();
    await router.push('/spotify');
    const browse = useSpotifyBrowse();
    browse.open({ type: 'album', uri: 'spotify:album:1', name: 'A', coverUrl: '' });
    await flushPromises();
    await back().trigger('click');
    await flushPromises();
    expect(browse.current.value).toBeUndefined();
    expect(router.currentRoute.value.path).toBe('/spotify');
    wrapper.unmount();
  });

  it('goes back with ⌘[ and forward with ⌘]', async () => {
    const { router, wrapper } = await setup();
    await router.push('/albums');
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '[', metaKey: true }));
    await popped();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe('/');
    window.dispatchEvent(new KeyboardEvent('keydown', { key: ']', metaKey: true }));
    await popped();
    await flushPromises();
    expect(router.currentRoute.value.path).toBe('/albums');
    wrapper.unmount();
  });
});
