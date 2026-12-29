import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { type Component, defineComponent, h } from 'vue';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter, type Router, RouterView } from 'vue-router';
import type { SearchResult, Session, SpotifySearchResult, SpotifyState } from '@/api/types';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import SearchView from './SearchView.vue';

/** The library lookup of the Spotify pages, which answers no match here. */
const matchUrl = '/api/v1/library/match';

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

function spotifyState(connected: boolean): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account: { ...account, connected },
    player: null,
    devices: [
      {
        id: 'dev-mac',
        name: 'Test Mac',
        type: 'Computer',
        active: false,
        volume: 50,
        restricted: false,
        soloist: true,
      },
    ],
  };
}

const artist = {
  id: 7,
  name: 'Test Artist',
  sortName: 'Test Artist',
  albumCount: 1,
  trackCount: 1,
};
const track = {
  id: 3,
  title: 'Sine Track',
  artist: 'Test Artist',
  album: 'Test Album',
  albumArtist: 'Test Artist',
  durationMs: 180_000,
  codec: 'flac',
  container: 'flac',
  mime: 'audio/flac',
  lossless: true,
  size: 1,
};
const album = {
  id: 5,
  title: 'Sine Album',
  albumArtist: 'Test Artist',
  compilation: false,
  trackCount: 1,
  discCount: 1,
  durationMs: 180_000,
  addedAt: 0,
};
const library = (found = true): SearchResult => ({
  artists: found ? [artist] : [],
  albums: found ? [album] : [],
  tracks: found ? [track] : [],
});
const page = <T>(items: T[]) => ({
  items,
  total: items.length,
  hasMore: false,
  next: items.length,
});
const spotifyAlbum = {
  uri: 'spotify:album:0000000000000000000001',
  name: 'Spotify Album',
  artists: ['Test Artist'],
  coverUrl: '',
  year: '2020',
  type: 'album' as const,
  url: '',
};
const spotifyTrack = {
  uri: 'spotify:track:0000000000000000000001',
  name: 'Sine 1',
  artists: ['Test Artist'],
  artistUris: ['spotify:artist:0000000000000000000009'],
  album: 'Spotify Album',
  albumUri: spotifyAlbum.uri,
  coverUrl: '',
  durationMs: 180_000,
  url: '',
};
const spotifyResults = (found = true): SpotifySearchResult => ({
  tracks: page([]),
  albums: page(found ? [spotifyAlbum] : []),
  artists: page([]),
});

/** The router view as App.vue renders it: a new view for every URL. */
const Routed = defineComponent(
  () => () =>
    h(RouterView, null, {
      default: ({ Component: c, route }: { Component?: Component; route: { fullPath: string } }) =>
        c ? h(c, { key: route.fullPath }) : null,
    }),
);

let wrapper: VueWrapper | undefined;
let router: Router;
let libraryBody: SearchResult;
let spotifyBody: SpotifySearchResult | { status: number };

beforeEach(() => {
  libraryBody = library();
  spotifyBody = spotifyResults();
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  useSpotifyBrowse().reset();
  useSpotifySearch().reset();
  useSpotifySearch().run('');
  useRecentSearches().clear();
  localStorage.clear();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove());
});

/** Where: 'spotify' the desktop app with a connected account, 'desktop' with none, 'browser'. */
async function setup(at: string, where: 'spotify' | 'desktop' | 'browser' = 'spotify') {
  if (where !== 'browser') {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = 'slimproto:00:00:00:00:00:00';
    document.head.append(meta);
  }
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const respond = (status: number, body?: unknown) =>
      Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
    if (url === matchUrl) return respond(200, { results: [] });
    if (init?.method === 'POST') return respond(204);
    if (url.startsWith('/api/v1/search?')) return respond(200, libraryBody);
    if (url.startsWith('/desktop/spotify/search?')) {
      if ('status' in spotifyBody) return respond(spotifyBody.status);
      return respond(200, spotifyBody);
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  if (where !== 'browser') useSpotifyStore().state = spotifyState(where === 'spotify');
  router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/search', name: 'search', component: SearchView },
      { path: '/spotify/:section?', name: 'spotify', component: { template: '<p />' } },
      { path: '/artists/:id', name: 'artist', component: { template: '<p />' } },
      { path: '/albums/:id', name: 'album', component: { template: '<p />' } },
    ],
  });
  await router.push(at);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(Routed, {
    global: { plugins: [pinia, router, [VueQueryPlugin, { queryClient }]] },
  });
  await flushPromises();
  const requests = (prefix: string) =>
    fetchMock.mock.calls.map(([u]) => u).filter((u) => u.startsWith(prefix));
  return {
    spotifyRequests: () => requests('/desktop/spotify/search?'),
    libraryRequests: () => requests('/api/v1/search?'),
    posts: () =>
      fetchMock.mock.calls.filter(([u, init]) => init?.method === 'POST' && u !== matchUrl),
  };
}

const has = (testid: string) => wrapper!.find(`[data-testid="${testid}"]`).exists();
const chips = () => wrapper!.findAll('[role="group"][aria-label="Search in"] button');
const pressed = () =>
  chips()
    .filter((c) => c.attributes('aria-pressed') === 'true')
    .map((c) => c.text());

describe('SearchView', () => {
  it('shows the library, then Spotify under its own heading, in All', async () => {
    const { spotifyRequests } = await setup('/search?q=sine');
    expect(chips().map((c) => c.text())).toEqual(['All', 'Library', 'Spotify']);
    expect(pressed()).toEqual(['All']);
    expect(wrapper!.get('[data-testid="search-library"]').text()).toContain('Test Artist');
    const group = wrapper!.get('section[data-testid="search-spotify"]');
    expect(group.get('h2').get('[role="img"]').attributes('aria-label')).toBe('Spotify');
    expect(group.get('h3').text()).toBe('Albums');
    expect(group.text()).toContain('Spotify Album');
    expect(spotifyRequests()).toHaveLength(1);
  });

  it('keeps the library when Spotify fails, with the error in its group', async () => {
    spotifyBody = { status: 500 };
    await setup('/search?q=sine');
    expect(wrapper!.get('[data-testid="search-library"]').text()).toContain('Test Artist');
    expect(wrapper!.find('[data-testid="search-spotify"] [role="alert"]').exists()).toBe(true);
    expect(wrapper!.text()).not.toContain('No results');
  });

  it('shows Spotify alone in its scope, kept on reload', async () => {
    const { spotifyRequests, libraryRequests } = await setup('/search?q=sine&in=spotify');
    expect(pressed()).toEqual(['Spotify']);
    expect(has('search-library')).toBe(false);
    expect(libraryRequests()).toEqual([]);
    expect(spotifyRequests()).toHaveLength(1);
    expect(wrapper!.get('[data-testid="search-spotify"] h2').text()).toBe('Albums');
  });

  it('shows the library alone in its scope, and asks Spotify nothing', async () => {
    const { spotifyRequests } = await setup('/search?q=sine&in=library');
    expect(pressed()).toEqual(['Library']);
    expect(has('search-library')).toBe(true);
    expect(has('search-spotify')).toBe(false);
    expect(spotifyRequests()).toEqual([]);
  });

  it('switches the scope with the chips, which are buttons in a labelled group', async () => {
    await setup('/search?q=sine');
    for (const c of chips()) expect(c.element.tagName).toBe('BUTTON');
    await chips()[2]!.trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/search?q=sine&in=spotify');
    expect(pressed()).toEqual(['Spotify']);
    await chips()[0]!.trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/search?q=sine');
  });

  it('says "No results" only when every group shown found nothing', async () => {
    libraryBody = library(false);
    await setup('/search?q=sine');
    expect(wrapper!.text()).not.toContain('No results');
    expect(wrapper!.get('[data-testid="search-spotify"]').text()).toContain('Spotify Album');
    wrapper!.unmount();
    spotifyBody = spotifyResults(false);
    await setup('/search?q=sine');
    expect(wrapper!.text()).toContain('No results');
  });

  it('asks Spotify once the typing pauses, and at once for a URL reached otherwise', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    const { spotifyRequests } = await setup('/search?q=sine');
    expect(spotifyRequests()).toHaveLength(1);
    useSpotifySearch().typed('square');
    await router.replace('/search?q=square');
    await flushPromises();
    expect(spotifyRequests()).toHaveLength(1);
    expect(has('search-spotify')).toBe(false);
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
    expect(spotifyRequests()).toHaveLength(2);
    expect(has('search-spotify')).toBe(true);
  });

  it('opens a Spotify album on /spotify and remembers the search with its scope', async () => {
    await setup('/search?q=sine&in=spotify');
    await wrapper!.get('[data-testid="spotify-search-album"] button').trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.name).toBe('spotify');
    expect(useSpotifyBrowse().current.value?.uri).toBe(spotifyAlbum.uri);
    expect(useSpotifySearch().from.value).toBe('/search?q=sine&in=spotify');
    expect(useRecentSearches().items.value).toEqual(['sp:sine']);
  });

  it("opens a Spotify song's artist from its name without playing the song", async () => {
    spotifyBody = { ...spotifyResults(), tracks: page([spotifyTrack]) };
    const { posts } = await setup('/search?q=sine');
    await wrapper!
      .get('[data-testid="spotify-search-track"] [data-testid="spotify-artist-link"]')
      .trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.name).toBe('spotify');
    expect(useSpotifyBrowse().current.value?.name).toBe('Test Artist');
    expect(posts()).toEqual([]);
    expect(useRecentSearches().items.value).toEqual(['sine']);
  });

  it('shows the results again on return from /spotify without asking Spotify again', async () => {
    const { spotifyRequests } = await setup('/search?q=sine&in=spotify');
    await router.push('/spotify');
    await router.push('/search?q=sine&in=spotify');
    await flushPromises();
    expect(wrapper!.get('[data-testid="search-spotify"]').text()).toContain('Spotify Album');
    expect(spotifyRequests()).toHaveLength(1);
  });

  it('remembers the search when a library result is followed', async () => {
    await setup('/search?q=sine&in=library');
    await wrapper!.get('[data-testid="search-library"] a').trigger('click');
    await flushPromises();
    expect(useRecentSearches().items.value).toEqual(['lib:sine']);
  });

  it.each([
    ['a song is played', '[data-testid="spotify-search-track"]'],
    ['an album is played', '[data-testid="spotify-album-play"]'],
    ['an artist is opened', '[data-testid="spotify-search-artist"]'],
  ])('remembers the Spotify search when %s', async (_, selector) => {
    spotifyBody = {
      tracks: page([spotifyTrack]),
      albums: page([spotifyAlbum]),
      artists: page([
        {
          uri: 'spotify:artist:0000000000000000000009',
          name: 'Test Artist',
          coverUrl: '',
          url: '',
        },
      ]),
    };
    await setup('/search?q=sine&in=spotify');
    await wrapper!.get(selector).trigger('click');
    await flushPromises();
    expect(useRecentSearches().items.value).toEqual(['sp:sine']);
  });

  it('remembers the search when a library track is played, not for its star or menu', async () => {
    await setup('/search?q=sine&in=library');
    await wrapper!.get('[aria-label="Add Sine Track to favourites"]').trigger('click');
    await wrapper!.get('[aria-label="More actions for Sine Track"]').trigger('click');
    await flushPromises();
    expect(useRecentSearches().items.value).toEqual([]);
    await wrapper!.get('[aria-label="Play Sine Track"]').trigger('click');
    await flushPromises();
    expect(useRecentSearches().items.value).toEqual(['lib:sine']);
  });

  it('remembers the search when a library album is played from its card', async () => {
    await setup('/search?q=sine&in=library');
    await wrapper!.get('[aria-label="Play Sine Album"]').trigger('click');
    await flushPromises();
    expect(useRecentSearches().items.value).toEqual(['lib:sine']);
  });

  it('remembers nothing for a pause from the card of the album that plays', async () => {
    await setup('/search?q=sine&in=library');
    const player = usePlayerStore();
    player.sessions[useDevicesStore().activeId] = {
      state: 'playing',
      track: { ...track, albumId: album.id },
    } as Session;
    await flushPromises();
    await wrapper!.get('[aria-label="Pause Sine Album"]').trigger('click');
    await flushPromises();
    expect(useRecentSearches().items.value).toEqual([]);
  });

  it('sends Spotify at most 200 bytes of a longer term', async () => {
    const long = 'ż'.repeat(150);
    const { spotifyRequests } = await setup(`/search?q=${encodeURIComponent(long)}`);
    const sent = new URL(spotifyRequests()[0]!, 'http://localhost').searchParams.get('q')!;
    expect(sent).toBe('ż'.repeat(100));
  });

  describe.each(['browser', 'desktop'] as const)('without Spotify (%s)', (where) => {
    it('shows the library alone, with no chips, whatever the URL asks', async () => {
      const { spotifyRequests } = await setup('/search?q=sine&in=spotify', where);
      expect(chips()).toHaveLength(0);
      expect(has('search-scope')).toBe(false);
      expect(wrapper!.get('[data-testid="search-library"]').text()).toContain('Test Artist');
      expect(has('search-spotify')).toBe(false);
      expect(spotifyRequests()).toEqual([]);
    });

    it('remembers nothing when a result is followed', async () => {
      await setup('/search?q=sine', where);
      await wrapper!.get('[data-testid="search-library"] a').trigger('click');
      await flushPromises();
      expect(useRecentSearches().items.value).toEqual([]);
    });
  });
});
