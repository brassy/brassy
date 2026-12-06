import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type {
  SpotifyAlbumSummary,
  SpotifyArtistSummary,
  SpotifyContext,
  SpotifyPage,
  SpotifySearchResult,
  SpotifyState,
  SpotifyTrack,
} from '@/api/types';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifySearch from './SpotifySearch.vue';

const id = (n: number) => String(n).padStart(22, '0');

function track(n: number): SpotifyTrack {
  return {
    uri: `spotify:track:${id(n)}`,
    name: `Sine ${n}`,
    artists: ['Test Artist'],
    album: 'Test Album',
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

const artistItem: SpotifyArtistSummary = {
  uri: `spotify:artist:${id(1)}`,
  name: 'Artist 1',
  coverUrl: 'https://img.example/search-artist.jpg',
  url: '',
};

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

const current: SpotifyState = {
  soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
  account,
  player: null,
  devices: [mac],
};

const results: SpotifySearchResult = {
  tracks: { items: [track(1)], total: 1, hasMore: false, next: 1 },
  albums: { items: [album(1), album(2)], total: 2, hasMore: false, next: 2 },
  artists: { items: [artistItem], total: 1, hasMore: false, next: 1 },
};

function albumContext(uri: string): SpotifyContext {
  return {
    uri,
    type: 'album',
    name: 'Album',
    owner: '',
    coverUrl: '',
    url: '',
    total: 3,
    tracks: range(1, 3).map(track),
    unavailable: '',
  };
}

const page = (from: number, to: number, hasMore: boolean): SpotifyPage<SpotifyAlbumSummary> => ({
  items: range(from, to).map(album),
  total: 12,
  hasMore,
  next: to,
});

let wrapper: VueWrapper | undefined;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  useSpotifySearch().reset();
  useSpotifyBrowse().reset();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

async function setup(context: (uri: string) => SpotifyContext = albumContext) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const respond = (status: number, body?: unknown) =>
      Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
    if (init?.method === 'POST') return respond(204);
    if (url.startsWith('/desktop/spotify/state')) return respond(200, current);
    if (url.startsWith('/desktop/spotify/search?')) return respond(200, results);
    if (url.startsWith('/desktop/spotify/context?')) {
      return respond(200, context(new URL(url, 'http://localhost').searchParams.get('uri')!));
    }
    if (url.startsWith('/desktop/spotify/artist-albums?')) {
      const offset = new URL(url, 'http://localhost').searchParams.get('offset');
      return respond(200, offset === '10' ? page(11, 12, false) : page(1, 10, true));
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
  const urls = (prefix: string) =>
    fetchMock.mock.calls.map(([u]) => u).filter((u) => u.startsWith(prefix));
  const posts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  await wrapper.get('input[type="search"]').setValue('sine');
  await vi.advanceTimersByTimeAsync(300);
  await flushPromises();
  return { wrapper, urls, posts };
}

const rows = (w: VueWrapper, testid: string) => w.findAll(`[data-testid="${testid}"]`);

describe('SpotifyBrowse', () => {
  it('opens an album from the results and lists its tracks', async () => {
    const { wrapper, urls } = await setup();
    await rows(wrapper, 'spotify-search-album')[1]!.trigger('click');
    await flushPromises();
    expect(urls('/desktop/spotify/context?')).toEqual([
      `/desktop/spotify/context?uri=${encodeURIComponent(album(2).uri)}`,
    ]);
    expect(wrapper.find('[data-testid="spotify-search-track"]').exists()).toBe(false);
    expect(wrapper.get('h2').text()).toBe('Album 2');
    expect(rows(wrapper, 'spotify-browse-track').map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 1'),
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
    ]);
  });

  it('plays a clicked album row inside the album, and Play from its start', async () => {
    const { wrapper, posts } = await setup();
    await rows(wrapper, 'spotify-search-album')[0]!.trigger('click');
    await flushPromises();
    await rows(wrapper, 'spotify-browse-track')[1]!.trigger('click');
    await wrapper.get('[data-testid="spotify-browse-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: album(1).uri, offsetUri: track(2).uri, deviceId: 'dev-mac' },
      ],
      ['/desktop/spotify/player/play', { contextUri: album(1).uri, deviceId: 'dev-mac' }],
    ]);
  });

  it('marks the album row that plays', async () => {
    const { wrapper } = await setup();
    useSpotifyStore().state = {
      ...current,
      player: {
        device: { id: 'dev-1', name: 'Speaker', type: 'Speaker', volume: 40, restricted: false },
        playing: true,
        track: track(3),
        context: null,
        positionMs: 0,
        shuffle: false,
        repeat: 'off',
      },
    };
    await rows(wrapper, 'spotify-search-album')[0]!.trigger('click');
    await flushPromises();
    const tracks = rows(wrapper, 'spotify-browse-track');
    expect(tracks.map((r) => r.attributes('aria-current'))).toEqual([undefined, undefined, 'true']);
    expect(tracks[2]!.classes()).toContain('text-accent');
    // The icon stands in for the number.
    expect(tracks[2]!.find('svg').exists()).toBe(true);
    expect(tracks[0]!.find('svg').exists()).toBe(false);
  });

  it('takes an artist’s image from its context when it was opened from a name', async () => {
    const uri = `spotify:artist:${id(1)}`;
    const { wrapper, urls } = await setup((u) => ({
      ...albumContext(u),
      type: 'artist',
      name: 'Black Sabbath',
      coverUrl: 'https://img.example/artist.jpg',
      tracks: [],
    }));
    useSpotifyBrowse().openArtistByUri(uri, 'Artist');
    await flushPromises();
    expect(urls('/desktop/spotify/context?')).toEqual([
      `/desktop/spotify/context?uri=${encodeURIComponent(uri)}`,
    ]);
    expect(wrapper.get('[data-testid="spotify-browse"] img').attributes('src')).toBe(
      'https://img.example/artist.jpg',
    );
    expect(wrapper.get('h2').text()).toBe('Black Sabbath');
  });

  it('lists an artist’s albums, fetches more, and plays the artist', async () => {
    const { wrapper, urls, posts } = await setup();
    await rows(wrapper, 'spotify-search-artist')[0]!.trigger('click');
    await flushPromises();
    expect(urls('/desktop/spotify/artist-albums?')).toEqual([
      `/desktop/spotify/artist-albums?id=${id(1)}`,
    ]);
    expect(rows(wrapper, 'spotify-browse-album')).toHaveLength(10);
    await wrapper.get('button.btn:not([data-testid])').trigger('click');
    await flushPromises();
    expect(urls('/desktop/spotify/artist-albums?')[1]).toBe(
      `/desktop/spotify/artist-albums?id=${id(1)}&offset=10`,
    );
    expect(rows(wrapper, 'spotify-browse-album')).toHaveLength(12);
    expect(wrapper.find('button.btn:not([data-testid])').exists()).toBe(false);

    await wrapper.get('[data-testid="spotify-browse-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', { contextUri: artistItem.uri, deviceId: 'dev-mac' }],
    ]);
  });

  it('opens an album from an artist, and Back steps back one view at a time', async () => {
    const { wrapper, urls } = await setup();
    await rows(wrapper, 'spotify-search-artist')[0]!.trigger('click');
    await flushPromises();
    await rows(wrapper, 'spotify-browse-album')[2]!.trigger('click');
    await flushPromises();
    expect(urls('/desktop/spotify/context?')).toEqual([
      `/desktop/spotify/context?uri=${encodeURIComponent(album(3).uri)}`,
    ]);
    expect(wrapper.get('h2').text()).toBe('Album 3');

    await wrapper.get('[data-testid="spotify-browse-back"]').trigger('click');
    expect(wrapper.get('h2').text()).toBe('Artist 1');
    await wrapper.get('[data-testid="spotify-browse-back"]').trigger('click');
    expect(rows(wrapper, 'spotify-search-album')).toHaveLength(2);
  });

  it('returns from Back to the results with the term kept', async () => {
    const { wrapper, urls } = await setup();
    await rows(wrapper, 'spotify-search-album')[0]!.trigger('click');
    await flushPromises();
    await wrapper.get('[data-testid="spotify-browse-back"]').trigger('click');
    await flushPromises();
    expect((wrapper.get('input').element as HTMLInputElement).value).toBe('sine');
    expect(rows(wrapper, 'spotify-search-track')).toHaveLength(1);
    // The results come from the cache, not another search.
    expect(urls('/desktop/spotify/search?')).toHaveLength(1);
  });

  it('says so when an album has no tracks', async () => {
    const { wrapper } = await setup((uri) => ({
      ...albumContext(uri),
      tracks: [],
      total: 0,
    }));
    await rows(wrapper, 'spotify-search-album')[0]!.trigger('click');
    await flushPromises();
    expect(wrapper.text()).toContain('Spotify lists no tracks for this album.');
  });

  const playlistUri = `spotify:playlist:${id(1)}`;
  const playlistContext = (uri: string): SpotifyContext => ({
    ...albumContext(uri),
    type: 'playlist',
    name: 'Test Playlist',
    owner: 'Listener',
  });

  it('opens a playlist like an album: lists its tracks, plays a row inside it, and Play', async () => {
    const { wrapper, urls, posts } = await setup(playlistContext);
    useSpotifyBrowse().openContext(playlistUri, 'playlist', 'Test Playlist', '');
    await flushPromises();
    expect(urls('/desktop/spotify/context?')).toEqual([
      `/desktop/spotify/context?uri=${encodeURIComponent(playlistUri)}`,
    ]);
    expect(wrapper.get('h2').text()).toBe('Test Playlist');
    expect(wrapper.get('header p').text()).toBe('Playlist');
    expect(rows(wrapper, 'spotify-browse-track')).toHaveLength(3);
    await rows(wrapper, 'spotify-browse-track')[1]!.trigger('click');
    await wrapper.get('[data-testid="spotify-browse-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: playlistUri, offsetUri: track(2).uri, deviceId: 'dev-mac' },
      ],
      ['/desktop/spotify/player/play', { contextUri: playlistUri, deviceId: 'dev-mac' }],
    ]);
  });

  it('opens Liked Songs as a collection', async () => {
    const likedUri = 'spotify:user:test:collection';
    const { wrapper, urls, posts } = await setup((uri) => ({
      ...albumContext(uri),
      type: 'collection',
    }));
    useSpotifyBrowse().openContext(likedUri, 'collection', 'Liked Songs', '');
    await flushPromises();
    expect(urls('/desktop/spotify/context?')).toEqual([
      `/desktop/spotify/context?uri=${encodeURIComponent(likedUri)}`,
    ]);
    expect(wrapper.get('h2').text()).toBe('Liked Songs');
    expect(wrapper.get('header p').text()).toBe('Liked Songs');
    await rows(wrapper, 'spotify-browse-track')[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: likedUri, offsetUri: track(1).uri, deviceId: 'dev-mac' },
      ],
    ]);
  });

  it('shows the restricted notice instead of tracks', async () => {
    const { wrapper } = await setup((uri) => ({
      ...playlistContext(uri),
      tracks: null,
      unavailable: 'restricted',
    }));
    useSpotifyBrowse().openContext(playlistUri, 'playlist', 'Test Playlist', '');
    await flushPromises();
    expect(wrapper.text()).toContain("Spotify doesn't share this list's tracks with apps.");
    expect(rows(wrapper, 'spotify-browse-track')).toHaveLength(0);
  });

  it('asks to allow access again when a scope is missing', async () => {
    const { wrapper } = await setup((uri) => ({
      ...playlistContext(uri),
      tracks: null,
      unavailable: 'reconnect',
    }));
    useSpotifyBrowse().openContext(playlistUri, 'playlist', 'Test Playlist', '');
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-allow-access"]').exists()).toBe(true);
    expect(rows(wrapper, 'spotify-browse-track')).toHaveLength(0);
  });
});
