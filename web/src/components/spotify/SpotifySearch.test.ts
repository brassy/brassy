import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifySearchResult,
  SpotifyState,
  SpotifyTrack,
} from '@/api/types';
import { useRecentSearches } from '@/composables/useRecentSearches';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import SpotifySearch from './SpotifySearch.vue';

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

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  useSpotifySearch().reset();
  useSpotifyBrowse().reset();
  useRecentSearches().clear();
  localStorage.clear();
  vi.useRealTimers();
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
    if (init?.method === 'POST') return respond(204);
    if (url.startsWith('/desktop/spotify/state')) return respond(200, current);
    if (url.startsWith('/desktop/spotify/search?')) {
      const r = search(new URL(url, 'http://localhost').searchParams);
      if ('status' in r) return Promise.resolve(new Response(r.text, { status: r.status }));
      return respond(200, r);
    }
    if (url.startsWith('/desktop/spotify/artist-albums?')) {
      return respond(200, { items: range(1, 3).map(album), total: 3, hasMore: false, next: 3 });
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = current;
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(SpotifySearch, {
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
  });
  const searches = () =>
    fetchMock.mock.calls
      .map(([url]) => url)
      .filter((u) => u.startsWith('/desktop/spotify/search?'))
      .map((u) => Object.fromEntries(new URL(u, 'http://localhost').searchParams));
  const posts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  return { wrapper, searches, posts, fetchMock };
}

/** Lets the debounce run out and the answers arrive. */
async function settle() {
  await vi.advanceTimersByTimeAsync(300);
  await flushPromises();
  await vi.advanceTimersByTimeAsync(0);
  await flushPromises();
}

async function type(w: VueWrapper, text: string) {
  await w.get('input[type="search"]').setValue(text);
}

const names = (w: VueWrapper, testid: string) =>
  w.findAll(`[data-testid="${testid}"]`).map((r) => r.text());

describe('SpotifySearch', () => {
  it('sends one request for a term typed in bursts, once the typing pauses', async () => {
    const { wrapper, searches } = await setup();
    await type(wrapper, 's');
    await vi.advanceTimersByTimeAsync(100);
    await type(wrapper, 'si');
    await vi.advanceTimersByTimeAsync(100);
    await type(wrapper, ' sine ');
    await vi.advanceTimersByTimeAsync(299);
    expect(searches()).toEqual([]);
    await settle();
    expect(searches()).toEqual([{ q: 'sine' }]);
    expect(wrapper.get('input').attributes('placeholder')).toBe('Search Spotify');
  });

  it('clears the term, the results and what the player bar opened when the home button is clicked', async () => {
    const { wrapper, searches } = await setup();
    await type(wrapper, 'sine');
    await settle();
    expect(useSpotifySearch().open.value).toBe(true);
    await wrapper.get('[data-testid="spotify-home-button"]').trigger('click');
    await settle();
    expect(useSpotifySearch().open.value).toBe(false);
    expect(useSpotifySearch().term.value).toBe('');
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('');
    expect(useSpotifyBrowse().showPlaying.value).toBe(false);
    expect(searches()).toEqual([{ q: 'sine' }]);
  });

  it('keeps text typed within the debounce as the term when the page unmounts', async () => {
    const { wrapper } = await setup();
    await type(wrapper, 'sine');
    wrapper.unmount();
    expect(useSpotifySearch().text.value).toBe('sine');
    expect(useSpotifySearch().term.value).toBe('sine');
  });

  it('sends nothing for an empty or blank term', async () => {
    const { wrapper, searches } = await setup();
    await type(wrapper, '   ');
    await settle();
    expect(searches()).toEqual([]);
    expect(wrapper.find('section section').exists()).toBe(false);
  });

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
    expect(names(wrapper, 'spotify-search-artist')).toEqual(['Artist 1']);
    // Only the songs have more.
    expect(wrapper.findAll('button.more').map((b) => b.text())).toEqual(['Show more songs']);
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
    await wrapper.get('button.more').trigger('click');
    await settle();
    expect(searches()).toEqual([{ q: 'sine' }, { q: 'sine', type: 'track', offset: '8' }]);
    const rows = names(wrapper, 'spotify-search-track');
    expect(rows).toHaveLength(16);
    expect(rows[8]).toContain('Sine 9');
    expect(names(wrapper, 'spotify-search-album')).toHaveLength(2);

    await wrapper.get('button.more').trigger('click');
    await settle();
    expect(searches()[2]).toEqual({ q: 'sine', type: 'track', offset: '18' });
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(23);
    expect(wrapper.find('button.more').exists()).toBe(false);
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
    await wrapper.get('button.more').trigger('click');
    await settle();
    await type(wrapper, 'square');
    await settle();
    expect(searches().at(-1)).toEqual({ q: 'square' });
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(10);
    await wrapper.get('button.more').trigger('click');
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

  it('pauses a musicd player that plays when a song or an album starts', async () => {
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
    await wrapper.get('button.more').trigger('click');
    await settle();
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(10);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      "Spotify didn't send the search results",
    ]);
    expect(wrapper.get('button.more').attributes('disabled')).toBeUndefined();
  });

  it("opens a song's artist or album from its name without playing the song", async () => {
    const { wrapper, posts } = await setup();
    await type(wrapper, 'sine');
    await settle();
    const row = wrapper.get('[data-testid="spotify-search-track"]');
    await row.get('[data-testid="spotify-artist-link"]').trigger('click');
    await settle();
    expect(wrapper.get('[data-testid="spotify-detail"]').attributes('aria-label')).toBe(
      'Test Artist',
    );
    await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
    await row.get('[data-testid="spotify-album-link"]').trigger('click');
    await settle();
    expect(wrapper.get('[data-testid="spotify-detail"]').attributes('aria-label')).toBe(
      'Test Album',
    );
    expect(posts()).toEqual([]);
  });

  it('opens an album from an artist, and Back steps back one view at a time', async () => {
    const { wrapper } = await setup();
    await type(wrapper, 'sine');
    await settle();
    await wrapper.get('[data-testid="spotify-search-artist"]').trigger('click');
    await settle();
    await wrapper.findAll('[data-testid="spotify-detail-album"]')[2]!.trigger('click');
    await settle();
    expect(wrapper.get('[data-testid="spotify-detail"]').attributes('aria-label')).toBe('Album 3');

    await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
    expect(wrapper.get('[data-testid="spotify-detail"]').attributes('aria-label')).toBe('Artist 1');
    await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(false);
    expect(names(wrapper, 'spotify-search-album')).toHaveLength(2);
  });

  it('returns from Back to the results with the term kept, without searching again', async () => {
    const { wrapper, searches } = await setup();
    await type(wrapper, 'sine');
    await settle();
    await wrapper.get('[data-testid="spotify-search-album"]').trigger('click');
    await settle();
    await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
    await settle();
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('sine');
    expect(names(wrapper, 'spotify-search-track')).toHaveLength(10);
    expect(searches()).toHaveLength(1);
  });

  describe('recent searches', () => {
    const recent = () => useRecentSearches().items.value;
    const rows = (w: VueWrapper) =>
      w.findAll('[data-testid="spotify-recent-search"]').map((r) => r.text());
    const shown = (w: VueWrapper) =>
      (w.get('[data-testid="spotify-recent-searches"]').element as HTMLElement).style.display !==
      'none';

    it('remembers a term on Enter and searches at once, without the debounce', async () => {
      const { wrapper, searches } = await setup();
      const input = wrapper.get('input');
      await input.setValue(' sine ');
      await input.trigger('keydown', { key: 'Enter' });
      await flushPromises();
      expect(recent()).toEqual(['sine']);
      expect(useSpotifySearch().term.value).toBe('sine');
      expect(searches()).toEqual([{ q: 'sine' }]);
    });

    it('remembers nothing for typing alone, or an Enter on a blank box', async () => {
      const { wrapper } = await setup();
      await type(wrapper, 'sine');
      await settle();
      expect(recent()).toEqual([]);
      await type(wrapper, '  ');
      await wrapper.get('input').trigger('keydown', { key: 'Enter' });
      expect(recent()).toEqual([]);
    });

    it('remembers the term when a song is played or an album or artist is opened', async () => {
      const { wrapper } = await setup();
      await type(wrapper, 'sine');
      await settle();
      await wrapper.findAll('[data-testid="spotify-search-track"]')[0]!.trigger('click');
      expect(recent()).toEqual(['sine']);
      useRecentSearches().clear();
      await wrapper.get('[data-testid="spotify-search-album"]').trigger('click');
      expect(recent()).toEqual(['sine']);
      useRecentSearches().clear();
      useSpotifyBrowse().clear();
      await settle();
      await wrapper.get('[data-testid="spotify-search-artist"]').trigger('click');
      expect(recent()).toEqual(['sine']);
    });

    it("remembers the term when a result song's artist or album name is opened", async () => {
      const { wrapper } = await setup();
      await type(wrapper, 'sine');
      await settle();
      const row = wrapper.get('[data-testid="spotify-search-track"]');
      await row.get('[data-testid="spotify-artist-link"]').trigger('click');
      expect(recent()).toEqual(['sine']);
      useRecentSearches().clear();
      await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
      await row.get('[data-testid="spotify-album-link"]').trigger('click');
      expect(recent()).toEqual(['sine']);
    });

    it('leaves the arrows to the caret while the box holds text', async () => {
      useRecentSearches().add('one');
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      await input.trigger('focus');
      await input.setValue('t');
      const down = new KeyboardEvent('keydown', { key: 'ArrowDown', cancelable: true });
      input.element.dispatchEvent(down);
      expect(down.defaultPrevented).toBe(false);
      await input.setValue('');
      const up = new KeyboardEvent('keydown', { key: 'ArrowUp', cancelable: true });
      input.element.dispatchEvent(up);
      expect(up.defaultPrevented).toBe(true);
    });

    it('lists the terms when the empty box is focused, and not when it holds text', async () => {
      useRecentSearches().add('one');
      useRecentSearches().add('two');
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      expect(shown(wrapper)).toBe(false);
      await input.trigger('focus');
      expect(shown(wrapper)).toBe(true);
      expect(rows(wrapper)).toEqual(['two', 'one']);
      expect(input.attributes('aria-expanded')).toBe('true');
      await input.setValue('t');
      expect(shown(wrapper)).toBe(false);
    });

    it('stays closed without terms', async () => {
      const { wrapper } = await setup();
      await wrapper.get('input').trigger('focus');
      expect(shown(wrapper)).toBe(false);
    });

    it('searches a clicked term at once', async () => {
      useRecentSearches().add('one');
      useRecentSearches().add('two');
      const { wrapper, searches } = await setup();
      await wrapper.get('input').trigger('focus');
      await wrapper.findAll('[data-testid="spotify-recent-search"]')[1]!.trigger('click');
      await flushPromises();
      expect((wrapper.get('input').element as HTMLInputElement).value).toBe('one');
      expect(useSpotifySearch().term.value).toBe('one');
      expect(searches()).toEqual([{ q: 'one' }]);
      expect(recent()).toEqual(['one', 'two']);
      expect(shown(wrapper)).toBe(false);
    });

    it('picks with ArrowDown and Enter', async () => {
      useRecentSearches().add('one');
      useRecentSearches().add('two');
      const { wrapper, searches } = await setup();
      const input = wrapper.get('input');
      await input.trigger('focus');
      await input.trigger('keydown', { key: 'ArrowDown' });
      await input.trigger('keydown', { key: 'ArrowDown' });
      expect(input.attributes('aria-activedescendant')).toBe(
        wrapper.findAll('[data-testid="spotify-recent-search"]')[1]!.attributes('id'),
      );
      await input.trigger('keydown', { key: 'Enter' });
      await flushPromises();
      expect(searches()).toEqual([{ q: 'one' }]);
    });

    it('removes one term with its X, and clears all', async () => {
      useRecentSearches().add('one');
      useRecentSearches().add('two');
      const { wrapper } = await setup();
      await wrapper.get('input').trigger('focus');
      await wrapper.get('[aria-label="Remove two"]').trigger('click');
      expect(recent()).toEqual(['one']);
      expect(rows(wrapper)).toEqual(['one']);
      await wrapper.get('[data-testid="spotify-recent-clear"]').trigger('click');
      expect(recent()).toEqual([]);
      expect(shown(wrapper)).toBe(false);
    });

    it('keeps the list when Enter follows the X of a term that was active', async () => {
      for (const t of ['one', 'two', 'three']) useRecentSearches().add(t);
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      await input.trigger('focus');
      for (let i = 0; i < 3; i++) await input.trigger('keydown', { key: 'ArrowDown' });
      await wrapper.get('[aria-label="Remove one"]').trigger('click');
      await input.trigger('keydown', { key: 'Enter' });
      expect(recent()).toEqual(['three', 'two']);
    });

    it('closes on Escape and opens again with ArrowDown', async () => {
      useRecentSearches().add('one');
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      await input.trigger('focus');
      await input.trigger('keydown', { key: 'Escape' });
      expect(shown(wrapper)).toBe(false);
      await input.trigger('keydown', { key: 'ArrowDown' });
      expect(shown(wrapper)).toBe(true);
      expect(input.attributes('aria-activedescendant')).toBe(
        wrapper.findAll('[data-testid="spotify-recent-search"]')[0]!.attributes('id'),
      );
    });

    it('opens on its last term with ArrowUp, never on "Clear recent searches"', async () => {
      useRecentSearches().add('one');
      useRecentSearches().add('two');
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      await input.trigger('focus');
      await input.trigger('keydown', { key: 'Escape' });
      await input.trigger('keydown', { key: 'ArrowUp' });
      expect(input.attributes('aria-activedescendant')).toBe(
        wrapper.findAll('[data-testid="spotify-recent-search"]')[1]!.attributes('id'),
      );
    });

    it('stays closed when Escape empties a box that held text', async () => {
      useRecentSearches().add('one');
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      await input.setValue('sine');
      await input.trigger('focus');
      await input.trigger('keydown', { key: 'Escape' });
      await input.setValue('');
      expect(shown(wrapper)).toBe(false);
    });

    it('closes when the box loses focus', async () => {
      useRecentSearches().add('one');
      const { wrapper } = await setup();
      const input = wrapper.get('input');
      await input.trigger('focus');
      await input.trigger('blur');
      expect(shown(wrapper)).toBe(false);
    });
  });
});
