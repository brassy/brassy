import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, RouterLinkStub, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifySearchResult,
  SpotifyState,
  SpotifyTrack,
} from '@/api/types';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { spotifyBrowse } from '@/composables/spotifyBrowse.testutil';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import SpotifySearchResults from './SpotifySearchResults.vue';

const id = (n: number) => String(n).padStart(22, '0');

function track(n: number): SpotifyTrack {
  return {
    uri: `spotify:track:${id(n)}`,
    name: `Sine ${n}`,
    artists: ['Test Artist'],
    artistUris: [`spotify:artist:${id(90)}`],
    album: 'Test Album',
    albumUri: `spotify:album:${id(91)}`,
    coverUrl: '',
    durationMs: 180_000,
    url: '',
  };
}

function album(n: number): SpotifyAlbumSummary {
  return {
    uri: `spotify:album:${id(n)}`,
    name: `Album ${n}`,
    artists: ['Test Artist'],
    artistUris: [`spotify:artist:${id(90)}`],
    coverUrl: '',
    year: '2020',
    type: 'album',
    url: '',
  };
}

function artist(n: number): SpotifyArtistSummary {
  return { uri: `spotify:artist:${id(n)}`, name: `Artist ${n}`, coverUrl: '', url: '' };
}

const range = (from: number, to: number) =>
  Array.from({ length: to - from + 1 }, (_, i) => from + i);

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

const mac = {
  id: 'dev-mac',
  name: 'Test Mac',
  type: 'Computer',
  active: false,
  volume: 50,
  restricted: false,
  soloist: true,
};

function state(patch: Partial<SpotifyState> = {}): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account,
    player: null,
    devices: [mac],
    ...patch,
  };
}

/** The first page of each type: 10 of 25 tracks, 2 albums, 1 artist. */
function results(): SpotifySearchResult {
  return {
    tracks: { items: range(1, 10).map(track), total: 25, hasMore: true, next: 10 },
    albums: { items: [album(1), album(2)], total: 2, hasMore: false, next: 2 },
    artists: { items: [artist(1)], total: 1, hasMore: false, next: 1 },
  };
}

let wrapper: VueWrapper | undefined;

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  spotifyBrowse().reset();
  useRecentSearches().clear();
  localStorage.clear();
  vi.unstubAllGlobals();
});

/** search answers GET /search with its URL params, or fails with a status and text. */
async function setup(
  search: (p: URLSearchParams) => SpotifySearchResult | { status: number; text: string } = () =>
    results(),
  current: SpotifyState = state(),
) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const respond = (status: number, body?: unknown) =>
      Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
    if (url === '/api/v1/library/match') return respond(200, { results: [] });
    if (init?.method === 'POST') return respond(204);
    if (url.startsWith('/desktop/spotify/state')) return respond(200, current);
    if (url.startsWith('/desktop/spotify/search?')) {
      const r = search(new URL(url, 'http://localhost').searchParams);
      if ('status' in r) return Promise.resolve(new Response(r.text, { status: r.status }));
      return respond(200, r);
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = current;
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(SpotifySearchResults, {
    props: { term: '' },
    global: {
      plugins: [pinia, [VueQueryPlugin, { queryClient }]],
      stubs: { RouterLink: RouterLinkStub },
    },
  });
  const searches = () =>
    fetchMock.mock.calls
      .map(([url]) => url)
      .filter((u) => u.startsWith('/desktop/spotify/search?'))
      .map((u) => Object.fromEntries(new URL(u, 'http://localhost').searchParams));
  const posts = () =>
    fetchMock.mock.calls
      .filter(([url, init]) => init?.method === 'POST' && url !== '/api/v1/library/match')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  return { wrapper, searches, posts, fetchMock };
}

/** Lets the answers arrive. */
async function settle() {
  await flushPromises();
}

/** Sets the term the results are for, as the page does once the typing pauses. */
async function type(w: VueWrapper, text: string) {
  await w.setProps({ term: text.trim() });
}

const names = (w: VueWrapper, testid: string) =>
  w.findAll(`[data-testid="${testid}"]`).map((r) => r.text());

describe('SpotifySearchResults', () => {
  it('shows songs, albums and artists', async () => {
    const { wrapper } = await setup();
    await type(wrapper, 'sine');
    await settle();
    expect(wrapper.findAll('h2').map((h) => h.text())).toEqual(['Songs', 'Albums', 'Artists']);
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(10);
    expect(names(wrapper, 'spotify-search-track')[0]).toContain('Sine 1');
    expect(names(wrapper, 'spotify-search-track')[0]).toContain('Test Artist · Test Album');
    expect(names(wrapper, 'spotify-search-album')).toEqual([
      expect.stringContaining('Album 1'),
      expect.stringContaining('Album 2'),
    ]);
    expect(names(wrapper, 'spotify-search-album')[0]).toContain('Test Artist · 2020');
    expect(
      wrapper
        .findAll('[data-testid="spotify-search-album"]')[0]!
        .find('[data-testid="spotify-artist-link"]')
        .exists(),
    ).toBe(true);
    expect(names(wrapper, 'spotify-search-artist')).toEqual(['Artist 1']);
    // Only the songs have more.
    expect(wrapper.findAll('[data-testid="spotify-search-more"]').map((b) => b.text())).toEqual([
      'Show more songs',
    ]);
  });

  it.each([
    ['Enter', true],
    [' ', false],
  ])('opens an artist with "%s"', async (key, leftToBrowser) => {
    const { wrapper } = await setup();
    await type(wrapper, 'sine');
    await settle();
    spotifyBrowse().reset();
    const row = wrapper.find('[data-testid="spotify-search-artist"]').element;
    const e = new KeyboardEvent('keydown', { key, cancelable: true });
    // A Space the row did not take would also play or pause.
    expect(row.dispatchEvent(e)).toBe(leftToBrowser);
    expect(spotifyBrowse().current.value).toMatchObject({ type: 'artist', name: 'Artist 1' });
  });

  it('fetches the next page of songs only from where the last one ended, and appends it', async () => {
    // Spotify sent 8 songs, then 10 entries of which the app skipped 2.
    const page = (from: number, to: number, next: number, hasMore: boolean) => ({
      tracks: { items: range(from, to).map(track), total: 25, hasMore, next },
      albums: null,
      artists: null,
    });
    const { wrapper, searches } = await setup((p) => {
      if (p.get('offset') === '8') return page(9, 16, 18, true);
      if (p.get('offset') === '18') return page(19, 25, 25, false);
      const r = results();
      return { ...r, tracks: { items: range(1, 8).map(track), total: 25, hasMore: true, next: 8 } };
    });
    await type(wrapper, 'sine');
    await settle();
    await wrapper.get('[data-testid="spotify-search-more"]').trigger('click');
    await settle();
    expect(searches()).toEqual([{ q: 'sine' }, { q: 'sine', type: 'track', offset: '8' }]);
    const rows = names(wrapper, 'spotify-search-track');
    expect(rows).toHaveLength(16);
    expect(rows[8]).toContain('Sine 9');
    expect(names(wrapper, 'spotify-search-album')).toHaveLength(2);

    await wrapper.get('[data-testid="spotify-search-more"]').trigger('click');
    await settle();
    expect(searches()[2]).toEqual({ q: 'sine', type: 'track', offset: '18' });
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(23);
    expect(wrapper.find('[data-testid="spotify-search-more"]').exists()).toBe(false);
  });

  it("drops the songs fetched for the last term, and that term's more", async () => {
    const { wrapper, searches } = await setup((p) =>
      p.get('offset')
        ? {
            tracks: { items: range(11, 20).map(track), total: 25, hasMore: true, next: 20 },
            albums: null,
            artists: null,
          }
        : results(),
    );
    await type(wrapper, 'sine');
    await settle();
    await wrapper.get('[data-testid="spotify-search-more"]').trigger('click');
    await settle();
    await type(wrapper, 'square');
    await settle();
    expect(searches().at(-1)).toEqual({ q: 'square' });
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(10);
    await wrapper.get('[data-testid="spotify-search-more"]').trigger('click');
    await settle();
    expect(searches().at(-1)).toEqual({ q: 'square', type: 'track', offset: '10' });
  });

  it('plays a clicked song, or one picked by its button, alone on the start device', async () => {
    const { wrapper, posts } = await setup();
    await type(wrapper, 'sine');
    await settle();
    const rows = wrapper.findAll('[data-testid="spotify-search-track"]');
    expect(rows[2]!.get('button[aria-label="Play Sine 3"]').text()).toBe('Sine 3');
    await rows[2]!.trigger('click');
    await rows[0]!.get('button[aria-label="Play Sine 1"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', { trackUri: track(3).uri, deviceId: 'dev-mac' }],
      ['/desktop/spotify/player/play', { trackUri: track(1).uri, deviceId: 'dev-mac' }],
    ]);
  });

  it('pauses a Brassy player that plays when a song or an album starts', async () => {
    const { wrapper, fetchMock } = await setup();
    const devices = useDevicesStore();
    devices.activeId = 'dev-1';
    usePlayerStore().sessions = {
      'dev-1': { state: 'playing', detached: false },
    } as unknown as ReturnType<typeof usePlayerStore>['sessions'];
    await type(wrapper, 'sine');
    await settle();
    await wrapper.get('[data-testid="spotify-search-track"]').trigger('click');
    await flushPromises();
    const pauses = () =>
      fetchMock.mock.calls.filter(([url]) => String(url).endsWith('/sessions/dev-1/pause'));
    expect(pauses()).toHaveLength(1);
    await wrapper.get('[data-testid="spotify-album-play"]').trigger('click');
    await flushPromises();
    expect(pauses()).toHaveLength(2);
  });

  it('marks the song that plays, by the copy Spotify reports', async () => {
    // Another release of Sine 2: same name, artists and length, another URI.
    const playing = { ...track(2), uri: `spotify:track:${id(50)}`, artists: ['Test Artist'] };
    const { wrapper } = await setup(
      undefined,
      state({
        player: {
          device: { id: 'dev-1', name: 'Speaker', type: 'Speaker', volume: 40, restricted: false },
          playing: true,
          track: playing,
          context: null,
          positionMs: 0,
          shuffle: false,
          repeat: 'off',
        },
      }),
    );
    await type(wrapper, 'sine');
    await settle();
    const rows = wrapper.findAll('[data-testid="spotify-search-track"]');
    const marked = rows.map((r) => r.find('[data-testid="spotify-search-playing"]').exists());
    expect(marked).toEqual(rows.map((r) => r.attributes('aria-current') === 'true'));
    expect(rows.map((r) => r.attributes('aria-current'))).toEqual([
      undefined,
      'true',
      ...Array(8).fill(undefined),
    ]);
    expect(rows[1]!.classes()).toContain('text-accent');
    expect(rows[0]!.classes()).not.toContain('text-accent');
  });

  it('puts a menu on each song row, and on no album or artist', async () => {
    const { wrapper } = await setup();
    await type(wrapper, 'sine');
    await settle();
    const rows = wrapper.findAll('[data-testid="spotify-search-track"]');
    expect(rows).toHaveLength(10);
    for (const r of rows) expect(r.find('[data-testid="spotify-row-menu"]').exists()).toBe(true);
    expect(wrapper.findAll('[data-testid="spotify-row-menu"]')).toHaveLength(10);
  });

  it('queues a song from its menu without playing it', async () => {
    const { wrapper, posts } = await setup();
    await type(wrapper, 'sine');
    await settle();
    const row = wrapper.get('[data-testid="spotify-search-track"]');
    await row.get('[data-testid="spotify-row-menu"]').trigger('click');
    await flushPromises();
    await row.get('[data-testid="spotify-row-menu-queue"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/queue', { uri: track(1).uri, deviceId: 'dev-mac' }],
    ]);
  });

  it('plays nothing with no device to start on', async () => {
    const { wrapper, posts } = await setup(undefined, state({ devices: [] }));
    await type(wrapper, 'sine');
    await settle();
    const row = wrapper.get('[data-testid="spotify-search-track"]');
    expect(row.attributes('role')).toBeUndefined();
    await row.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
  });

  it('says when nothing matches', async () => {
    const { wrapper } = await setup(() => ({
      tracks: { items: [], total: 0, hasMore: false, next: 0 },
      albums: { items: [], total: 0, hasMore: false, next: 0 },
      artists: { items: [], total: 0, hasMore: false, next: 0 },
    }));
    await type(wrapper, 'zzz');
    await settle();
    expect(wrapper.get('[data-testid="spotify-search-empty"]').text()).toBe(
      'Nothing on Spotify matches “zzz”.',
    );
    expect(wrapper.find('h2').exists()).toBe(false);
  });

  it.each([
    [
      { status: 429, text: 'Spotify is busy; try again in 30 s' },
      'Spotify is busy; try again in 30 s',
    ],
    [{ status: 502, text: '' }, "Spotify didn't send the search results."],
  ])('shows why a search failed (%#)', async (failure, message) => {
    const { wrapper } = await setup(() => failure);
    await type(wrapper, 'sine');
    await settle();
    expect(wrapper.get('[role="alert"]').text()).toBe(message);
    expect(wrapper.find('h2').exists()).toBe(false);
  });

  it('keeps the results when a next page fails, and says why', async () => {
    const { wrapper } = await setup((p) =>
      p.get('offset') ? { status: 502, text: "Spotify didn't send the search results" } : results(),
    );
    await type(wrapper, 'sine');
    await settle();
    await wrapper.get('[data-testid="spotify-search-more"]').trigger('click');
    await settle();
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(10);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      "Spotify didn't send the search results",
    ]);
    expect(
      wrapper.get('[data-testid="spotify-search-more"]').attributes('disabled'),
    ).toBeUndefined();
  });
});
