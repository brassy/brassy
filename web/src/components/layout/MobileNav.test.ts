import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it } from 'vite-plus/test';
import { createMemoryHistory, createRouter } from 'vue-router';
import AppSidebar from './AppSidebar.vue';
import MobileNav from './MobileNav.vue';
import { spotifyOnly } from '@/lib/spotifyOnly';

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
  'spotify',
];

async function setup(path = '/', component: typeof MobileNav | typeof AppSidebar = MobileNav) {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: names.map((name) => ({
      path: name === 'home' ? '/' : name === 'spotify' ? '/spotify/:section?' : `/${name}`,
      name,
      component: { template: '<p />' },
    })),
  });
  await router.push(path);
  const w = mount(component, {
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

describe('Spotify entry', () => {
  function inApp() {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = 'slimproto:00:00:00:00:00:00';
    document.head.append(meta);
  }
  afterEach(() =>
    document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove()),
  );

  it('is in the sidebar and under More only in the desktop app', async () => {
    const browser = await setup();
    await browser.w.get('button[aria-controls="mobile-more"]').trigger('click');
    expect(browser.w.get('#mobile-more').text()).not.toContain('Spotify');
    browser.w.unmount();
    const sidebar = await setup('/', AppSidebar);
    expect(sidebar.w.text()).not.toContain('Spotify');
    sidebar.w.unmount();

    inApp();
    const app = await setup();
    await app.w.get('button[aria-controls="mobile-more"]').trigger('click');
    expect(app.w.get('#mobile-more').text()).toContain('Spotify');
    app.w.unmount();
    const appSidebar = await setup('/', AppSidebar);
    expect(appSidebar.w.get('a[href="/spotify"]').text()).toBe('Spotify');
    appSidebar.w.unmount();
  });

  const sections = 'ul[aria-label="Spotify"]';

  it('lists the Spotify sections under its entry only on a Spotify page', async () => {
    inApp();
    const app = await setup('/spotify/playlists', AppSidebar);
    const list = app.w.get(sections);
    expect(list.findAll('a').map((a) => [a.text(), a.attributes('href')])).toEqual([
      ['Home', '/spotify'],
      ['Playlists', '/spotify/playlists'],
      ['Liked Songs', '/spotify/liked'],
      ['Albums', '/spotify/albums'],
      ['Artists', '/spotify/artists'],
      ['Podcasts', '/spotify/podcasts'],
    ]);
    await app.router.push('/albums');
    await flushPromises();
    expect(app.w.find(sections).exists()).toBe(false);
    app.w.unmount();
  });

  it('lists no Spotify sections outside the desktop app', async () => {
    const browser = await setup('/spotify/playlists', AppSidebar);
    expect(browser.w.find(sections).exists()).toBe(false);
    browser.w.unmount();
  });

  it('marks the current section, not Home, and keeps the Spotify entry active', async () => {
    inApp();
    const app = await setup('/spotify/albums', AppSidebar);
    const current = app.w.get(sections).findAll('a[aria-current="page"]');
    expect(current.map((a) => a.text())).toEqual(['Albums']);
    expect(app.w.get(sections).get('a[href="/spotify"]').classes()).not.toContain('nav-active');
    expect(app.w.get('nav a[href="/spotify"]').classes()).toContain('nav-active');
    app.w.unmount();
  });
});

describe('Spotify-only mode', () => {
  afterEach(() => {
    spotifyOnly.value = false;
    document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove());
  });

  it('shows only what works without a server', async () => {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = 'slimproto:00:00:00:00:00:00';
    document.head.append(meta);
    spotifyOnly.value = true;
    const side = (await setup('/spotify', AppSidebar)).w;
    const links = side.findAll('a').map((a) => a.text());
    expect(links).toContain('Spotify');
    expect(links).toContain('Settings');
    expect(links).toContain('Queue');
    expect(links).not.toContain('Genres');
    expect(links).not.toContain('Devices');
    side.unmount();
    const bar = (await setup('/spotify')).w;
    expect(bar.text()).toContain('Search');
    expect(bar.text()).not.toContain('Artists');
    bar.unmount();
  });
});
