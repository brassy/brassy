import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { createMemoryHistory, createRouter } from 'vue-router';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState } from '@/api/types';
import { spotifyBrowse } from '@/composables/spotifyBrowse.testutil';
import { useAuthStore } from '@/stores/auth';
import { useSpotifyStore } from '@/stores/spotify';
import HomeView from './HomeView.vue';

function respond(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
}

const homeRouter = () =>
  createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', name: 'home', component: { template: '<div />' } }],
  });

describe('HomeView', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('shows library stats and shelves', async () => {
    const album = {
      id: 1,
      title: 'Album One',
      albumArtist: 'Artist',
      compilation: false,
      trackCount: 3,
      discCount: 1,
      durationMs: 1,
      addedAt: 0,
    };
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url.startsWith('/api/v1/library/stats'))
          return respond({
            tracks: 30,
            albums: 3,
            artists: 2,
            genres: 1,
            durationMs: 3_600_000,
            sizeBytes: 1,
            updateId: 1,
          });
        return respond({ items: [album] });
      }),
    );
    const wrapper = mount(HomeView, {
      global: {
        plugins: [
          createPinia(),
          homeRouter(),
          [VueQueryPlugin, { queryClient: new QueryClient() }],
        ],
        stubs: { RouterLink: RouterLinkStub },
      },
    });
    await flushPromises();
    expect(wrapper.get('[data-testid="stats"]').text()).toContain('3 albums');
    expect(wrapper.text()).toContain('Recently added');
    expect(wrapper.text()).toContain('Album One');
  });

  function mountEmpty(admin: boolean) {
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) =>
        url.startsWith('/api/v1/library/stats')
          ? respond({
              tracks: 0,
              albums: 0,
              artists: 0,
              genres: 0,
              durationMs: 0,
              sizeBytes: 0,
              updateId: 0,
            })
          : respond({ items: [] }),
      ),
    );
    const pinia = createPinia();
    setActivePinia(pinia);
    const auth = useAuthStore();
    auth.status = { enabled: true, user: { id: 1, username: 'u', admin } } as typeof auth.status;
    return mount(HomeView, {
      global: {
        plugins: [pinia, homeRouter(), [VueQueryPlugin, { queryClient: new QueryClient() }]],
        stubs: { RouterLink: RouterLinkStub },
      },
    });
  }

  it('points an admin to Settings for an empty library', async () => {
    const wrapper = mountEmpty(true);
    await flushPromises();
    expect(wrapper.text()).toContain('Your library is empty');
    expect(wrapper.text()).toContain('Add a music folder in Settings');
    expect(wrapper.findComponent(RouterLinkStub).exists()).toBe(true);
  });

  it('tells a plain user to ask an admin for an empty library', async () => {
    const wrapper = mountEmpty(false);
    await flushPromises();
    expect(wrapper.text()).toContain('Ask an admin to add a music folder.');
    expect(wrapper.text()).not.toContain('Settings');
    expect(wrapper.findComponent(RouterLinkStub).exists()).toBe(false);
  });

  describe('Spotify shelves', () => {
    const id = (n: number) => `spotify:playlist:${String(n).padStart(22, '0')}`;
    const playlist = (n: number) => ({
      uri: id(n),
      name: `Playlist ${n}`,
      coverUrl: '',
      owner: 'Listener',
      ownerId: 'user-1',
      spotifyOwned: false,
      collaborative: false,
      writable: true,
      total: 10,
      url: '',
    });
    const recentEntry = (n: number) => ({
      track: {
        uri: `spotify:track:${String(n).padStart(22, '0')}`,
        name: `Sine ${n}`,
        artists: ['Test Artist'],
        artistUris: [],
        album: 'Test Album',
        albumUri: '',
        coverUrl: '',
        durationMs: 1,
        url: '',
      },
      playedAt: '2026-01-01T00:00:00Z',
      context: { uri: id(n), type: 'playlist', name: `Recent ${n}`, coverUrl: '', url: '' },
    });
    const state = (connected: boolean) =>
      ({
        soloist: {
          mode: 'off',
          state: 'off',
          deviceName: 'Test Mac',
          remote: false,
          snapshot: null,
        },
        account: {
          configured: true,
          connected,
          user: 'Listener',
          error: '',
          redirectUri: '',
          reconnect: false,
        },
        player: null,
        devices: [],
      }) as SpotifyState;
    const libraryAlbum = {
      id: 1,
      title: 'Album One',
      albumArtist: 'Artist',
      compilation: false,
      trackCount: 3,
      discCount: 1,
      durationMs: 1,
      addedAt: 0,
    };
    const stats = (tracks: number) => ({
      tracks,
      albums: tracks,
      artists: 0,
      genres: 0,
      durationMs: 0,
      sizeBytes: 0,
      updateId: 1,
    });

    let meta: HTMLMetaElement | undefined;
    afterEach(() => {
      meta?.remove();
      meta = undefined;
      spotifyBrowse().reset();
    });

    async function setup(
      o: {
        desktop?: boolean;
        connected?: boolean;
        tracks?: number;
        recent?: 'ok' | 'fail';
        playlists?: 'ok' | 'fail';
      } = {},
    ) {
      if (o.desktop ?? true) {
        meta = document.createElement('meta');
        meta.name = 'brassy-desktop-player';
        meta.content = 'slimproto:00:00:00:00:00:00';
        document.head.append(meta);
      }
      const fetchMock = vi.fn((url: string) => {
        const u = new URL(url, 'http://localhost');
        if (u.pathname === '/api/v1/library/stats') return respond(stats(o.tracks ?? 3));
        if (u.pathname === '/desktop/spotify/recent')
          return o.recent === 'fail'
            ? Promise.resolve(new Response('recent down', { status: 502 }))
            : respond({ unavailable: '', before: '', entries: [recentEntry(1), recentEntry(2)] });
        if (u.pathname === '/desktop/spotify/playlists')
          return o.playlists === 'fail'
            ? Promise.resolve(new Response('playlists down', { status: 502 }))
            : respond({ items: [playlist(7), playlist(8)], hasMore: false, next: 0 });
        return respond({ items: o.tracks === 0 ? [] : [libraryAlbum] });
      });
      vi.stubGlobal('fetch', fetchMock);
      const pinia = createPinia();
      setActivePinia(pinia);
      useSpotifyStore().state = state(o.connected ?? true);
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [
          { path: '/', name: 'home', component: { template: '<div />' } },
          { path: '/search', name: 'search', component: { template: '<div />' } },
          { path: '/spotify', name: 'spotify', component: { template: '<div />' } },
          { path: '/albums/:id', name: 'album', component: { template: '<div />' } },
          { path: '/settings', name: 'settings', component: { template: '<div />' } },
        ],
      });
      await router.push('/');
      const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const wrapper = mount(HomeView, {
        global: { plugins: [pinia, router, [VueQueryPlugin, { queryClient }]] },
      });
      await flushPromises();
      return { wrapper, router };
    }

    const headings = (w: ReturnType<typeof mount>) => w.findAll('h2').map((h) => h.text());

    it('shows recently played and your playlists after the library shelves', async () => {
      const { wrapper } = await setup();
      const h = headings(wrapper);
      expect(h.slice(-2)).toEqual(['Spotify: Recently played', 'Spotify: Your playlists']);
      expect(wrapper.get('[data-testid="home-spotify-recent"]').text()).toContain('Recent 1');
      expect(wrapper.get('[data-testid="home-spotify-playlists"]').text()).toContain('Playlist 7');
    });

    it('shows them when the library is empty', async () => {
      const { wrapper } = await setup({ tracks: 0 });
      expect(wrapper.text()).toContain('Your library is empty');
      expect(headings(wrapper)).toContain('Spotify: Your playlists');
    });

    it('has no Spotify shelves outside the desktop app', async () => {
      const { wrapper } = await setup({ desktop: false });
      expect(wrapper.find('[data-testid="home-spotify-recent"]').exists()).toBe(false);
      expect(wrapper.find('[data-testid="home-spotify-playlists"]').exists()).toBe(false);
      expect(vi.mocked(fetch).mock.calls.some(([u]) => String(u).includes('/desktop/'))).toBe(
        false,
      );
    });

    it('has no Spotify shelves without a connected account', async () => {
      const { wrapper } = await setup({ connected: false });
      expect(wrapper.find('[data-testid="home-spotify-recent"]').exists()).toBe(false);
      expect(wrapper.find('[data-testid="home-spotify-playlists"]').exists()).toBe(false);
    });

    it('opens a card on the Spotify page', async () => {
      const { wrapper, router } = await setup();
      await wrapper
        .get('[data-testid="home-spotify-playlists"] [data-testid="home-spotify-card"] button')
        .trigger('click');
      await flushPromises();
      expect(router.currentRoute.value.name).toBe('spotify');
      expect(spotifyBrowse().current.value?.uri).toBe(id(7));
    });

    it('starts a fresh stack, so Back returns to the Spotify home', async () => {
      const { wrapper, router } = await setup();
      const browse = spotifyBrowse();
      // A detail opened from a search, with the player bar's track shown, then left for the Home.
      await router.push('/search?q=rock');
      browse.openArtistByUri('spotify:artist:0000000000000000000009', 'Left Open');
      browse.openPlaying();
      await flushPromises();
      await router.push('/');
      await wrapper
        .get('[data-testid="home-spotify-playlists"] [data-testid="home-spotify-card"] button')
        .trigger('click');
      await flushPromises();
      expect(browse.current.value?.uri).toBe(id(7));
      browse.back();
      await flushPromises();
      expect(browse.current.value).toBeUndefined();
      expect(browse.showPlaying.value).toBe(false);
      expect(router.currentRoute.value.name).toBe('spotify');
    });

    it('keeps the other shelf and the library when one fails', async () => {
      const { wrapper } = await setup({ recent: 'fail' });
      const recent = wrapper.get('[data-testid="home-spotify-recent"]');
      expect(recent.get('[role="alert"]').text()).toContain('recent down');
      expect(wrapper.get('[data-testid="home-spotify-playlists"]').text()).toContain('Playlist 7');
      expect(headings(wrapper)).toContain('Recently added');
    });

    it('shows the failure of the playlists shelf alone', async () => {
      const { wrapper } = await setup({ playlists: 'fail' });
      expect(wrapper.get('[data-testid="home-spotify-playlists"] [role="alert"]').text()).toContain(
        'playlists down',
      );
      expect(wrapper.get('[data-testid="home-spotify-recent"]').text()).toContain('Recent 1');
    });
  });
});
