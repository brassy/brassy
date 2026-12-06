import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter } from 'vue-router';
import type { SpotifyContext as Context, SpotifyState, SpotifyTrack } from '@/api/types';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifyContext from './SpotifyContext.vue';

const albumUri = 'spotify:album:0000000000000000000001';

function track(n: number): SpotifyTrack {
  return {
    uri: `spotify:track:00000000000000000000${String(n).padStart(2, '0')}`,
    name: `Sine ${n}`,
    artists: ['Test Artist'],
    album: 'Test Album',
    coverUrl: '',
    durationMs: 180_000,
    url: '',
  };
}

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

function state(patch: Partial<SpotifyState> = {}): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account,
    player: {
      device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume: 40, restricted: false },
      playing: true,
      track: track(2),
      context: { uri: albumUri, type: 'album' },
      positionMs: 10_000,
      shuffle: false,
      repeat: 'off',
    },
    devices: [],
    ...patch,
  };
}

function album(patch: Partial<Context> = {}): Context {
  return {
    uri: albumUri,
    type: 'album',
    name: 'Test Album',
    owner: 'Test Artist',
    coverUrl: '',
    url: 'https://open.spotify.com/album/0000000000000000000001',
    total: 3,
    tracks: [track(1), track(2), track(3)],
    unavailable: '',
    ...patch,
  };
}

let wrapper: VueWrapper | undefined;
type Scroll = (o?: unknown) => void;
let scroll: ReturnType<typeof vi.fn<Scroll>>;
const proto = HTMLElement.prototype as { scrollIntoView: Scroll };
const original = proto.scrollIntoView;

beforeEach(() => {
  scroll = vi.fn<Scroll>();
  proto.scrollIntoView = scroll;
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  proto.scrollIntoView = original;
  vi.unstubAllGlobals();
});

/** context is what GET /context answers: a context, or a failure's status and text. */
async function setup(
  current: SpotifyState,
  context: Context | { status: number; text: string } = album(),
  props: Record<string, unknown> = {},
) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const respond = (status: number, body?: unknown) =>
      Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
    if (init?.method === 'POST') return respond(204);
    if (url.startsWith('/desktop/spotify/state')) return respond(200, current);
    if (url.startsWith('/desktop/spotify/context')) {
      if ('status' in context) {
        return Promise.resolve(new Response(context.text, { status: context.status }));
      }
      return respond(200, context);
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = current;
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['spotify', 'settings'].map((name) => ({
      path: `/${name}`,
      name,
      component: { template: '<p />' },
    })),
  });
  await router.push('/spotify');
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(SpotifyContext, {
    props,
    global: { plugins: [pinia, router, [VueQueryPlugin, { queryClient }]] },
  });
  await flushPromises();
  const rows = () => wrapper!.findAll('[data-testid="spotify-context-row"]');
  const posts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  return { wrapper, fetchMock, rows, posts, queryClient };
}

describe('SpotifyContext', () => {
  it('shows the album with its tracks, the playing one marked and scrolled to', async () => {
    const { wrapper, fetchMock, rows } = await setup(state());
    expect(fetchMock.mock.calls.map(([url]) => url)).toContain(
      `/desktop/spotify/context?uri=${encodeURIComponent(albumUri)}`,
    );
    const header = wrapper.get('header').text();
    expect(header).toContain('Album');
    expect(header).toContain('Test Album');
    expect(header).toContain('Test Artist · 3 tracks · 9 min');
    expect(header).toContain('Playing on Spotify · Living room');
    expect(wrapper.get('section').attributes('aria-label')).toBe('Playing on Spotify');
    expect(rows().map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 1'),
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
    ]);
    const marked = rows().filter((r) => r.attributes('aria-current') === 'true');
    expect(marked).toHaveLength(1);
    expect(marked[0]!.text()).toContain('Sine 2');
    expect(marked[0]!.classes()).toContain('text-accent');
    expect(scroll).toHaveBeenCalledWith({ block: 'nearest' });
  });

  it('plays a clicked track, or one picked with Enter, in the album', async () => {
    const { rows, posts } = await setup(state());
    await rows()[2]!.trigger('click');
    await rows()[0]!.trigger('keydown', { key: 'Enter' });
    await flushPromises();
    const body = (n: number) => ({ contextUri: albumUri, offsetUri: track(n).uri });
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', body(3)],
      ['/desktop/spotify/player/play', body(1)],
    ]);
  });

  it('marks a track Spotify relinked, and plays it by the URI the list holds', async () => {
    const relinked = { ...track(9), linkedFrom: track(2).uri };
    const st = state();
    st.player!.track = { ...track(9) };
    const { rows, posts } = await setup(st, album({ tracks: [track(1), relinked, track(3)] }));
    const marked = rows().filter((r) => r.attributes('aria-current') === 'true');
    expect(marked).toHaveLength(1);
    expect(marked[0]!.text()).toContain('Sine 9');
    await marked[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', { contextUri: albumUri, offsetUri: track(2).uri }],
    ]);
  });

  it('marks the listed copy of a track from another release of its album', async () => {
    const st = state();
    st.player!.track = { ...track(2), uri: track(9).uri };
    const { rows } = await setup(st);
    const marked = rows().filter((r) => r.attributes('aria-current') === 'true');
    expect(marked).toHaveLength(1);
    expect(marked[0]!.text()).toContain('Sine 2');
  });

  it('marks no row for a track of the same name but another length', async () => {
    const st = state();
    st.player!.track = { ...track(2), uri: track(9).uri, durationMs: 240_000 };
    const { rows } = await setup(st);
    expect(rows().filter((r) => r.attributes('aria-current') === 'true')).toHaveLength(0);
  });

  it('plays nothing on a restricted device', async () => {
    const st = state();
    st.player!.device!.restricted = true;
    const { rows, posts } = await setup(st);
    expect(rows()).toHaveLength(3);
    expect(rows()[0]!.attributes('role')).toBeUndefined();
    await rows()[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
  });

  it("shows the Soloist's context without an account, with only the playing track", async () => {
    const { wrapper, fetchMock, rows, posts } = await setup(
      state({
        account: { ...account, connected: false },
        player: null,
        soloist: {
          mode: 'launch',
          state: 'playing',
          deviceName: 'Test Mac',
          remote: false,
          snapshot: {
            loggedIn: true,
            active: true,
            deviceName: 'Test Mac',
            playing: true,
            track: { ...track(2), artists: ['Test Artist'] },
            context: { uri: 'spotify:playlist:0000000000000000000005', name: 'Mix', coverUrl: '' },
            positionMs: 0,
            volume: 70,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
          },
        },
      }),
    );
    expect(fetchMock.mock.calls.some(([url]) => url.startsWith('/desktop/spotify/context'))).toBe(
      false,
    );
    expect(wrapper.get('header').text()).toContain('Playlist');
    expect(wrapper.get('header').text()).toContain('Mix');
    expect(rows()).toHaveLength(1);
    expect(rows()[0]!.text()).toContain('Sine 2');
    await rows()[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
  });

  it("plays on the Soloist when it shows the Soloist's paused track, not on another start device", async () => {
    const dev = (id: string, name: string, soloist = false) => ({
      id,
      name,
      type: 'Computer',
      active: false,
      volume: 50,
      restricted: false,
      soloist,
    });
    const { rows, posts } = await setup(
      state({
        player: null,
        devices: [dev('dev-tv', 'TV'), dev('dev-mac', 'Test Mac', true)],
        soloist: {
          mode: 'launch',
          state: 'ready',
          deviceName: 'Test Mac',
          remote: false,
          snapshot: {
            loggedIn: true,
            active: false,
            deviceName: 'Test Mac',
            playing: false,
            track: track(2),
            context: { uri: albumUri, name: 'Test Album', coverUrl: '' },
            positionMs: 0,
            volume: 70,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
          },
        },
      }),
    );
    useSpotifyStore().setStart('dev-tv');
    await rows()[2]!.trigger('click');
    await flushPromises();
    expect(posts()[0]![1]).toMatchObject({ deviceId: 'dev-mac' });
  });

  it("plays nothing while the Soloist's paused track is shown and the account doesn't list the Soloist", async () => {
    const dev = (id: string, name: string, soloist = false) => ({
      id,
      name,
      type: 'Computer',
      active: false,
      volume: 50,
      restricted: false,
      soloist,
    });
    const { rows, posts } = await setup(
      state({
        player: null,
        devices: [dev('dev-tv', 'TV')],
        soloist: {
          mode: 'launch',
          state: 'ready',
          deviceName: 'Test Mac',
          remote: false,
          snapshot: {
            loggedIn: true,
            active: false,
            deviceName: 'Test Mac',
            playing: false,
            track: track(2),
            context: { uri: albumUri, name: 'Test Album', coverUrl: '' },
            positionMs: 0,
            volume: 70,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
          },
        },
      }),
    );
    useSpotifyStore().setStart('dev-tv');
    await rows()[2]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
  });

  it('asks a sign-in without the scopes for access to the list', async () => {
    const playlist = 'spotify:playlist:0000000000000000000005';
    const st = state();
    st.player!.context = { uri: playlist, type: 'playlist' };
    const { wrapper, rows } = await setup(
      st,
      album({ uri: playlist, type: 'playlist', tracks: null, unavailable: 'reconnect' }),
    );
    const allow = wrapper.get('[data-testid="spotify-allow-access"]');
    expect(allow.text()).toContain('Spotify needs your permission');
    expect(allow.get('button').text()).toBe('Allow access');
    expect(rows()).toHaveLength(1);
  });

  it('says when Spotify keeps the list, showing only the playing track', async () => {
    const st = state();
    st.player!.context = { uri: 'spotify:playlist:0000000000000000000006', type: 'playlist' };
    const { wrapper, rows, posts } = await setup(
      st,
      album({ type: 'playlist', owner: 'Spotify', tracks: null, unavailable: 'restricted' }),
    );
    expect(wrapper.text()).toContain("Spotify doesn't share this list's tracks with apps.");
    expect(rows()).toHaveLength(1);
    expect(rows()[0]!.attributes('aria-current')).toBe('true');
    await rows()[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
  });

  it('scrolls to the new playing track, and not when only the list changes', async () => {
    const { rows, queryClient } = await setup(state());
    const spotify = useSpotifyStore();
    scroll.mockClear();
    spotify.state = { ...spotify.state!, player: { ...spotify.state!.player!, track: track(3) } };
    await flushPromises();
    expect(scroll).toHaveBeenCalledOnce();
    expect(scroll.mock.contexts[0]).toBe(rows()[2]!.element);
    expect(rows()[2]!.attributes('aria-current')).toBe('true');

    // A refetch that adds a track leaves the view where the user scrolled it.
    scroll.mockClear();
    queryClient.setQueryData(
      ['spotify-context', albumUri],
      album({ total: 4, tracks: [track(1), track(2), track(3), track(4)] }),
    );
    await flushPromises();
    expect(rows()).toHaveLength(4);
    expect(scroll).not.toHaveBeenCalled();
  });

  it('shows an artist as a header and the playing track, with no note', async () => {
    const st = state();
    st.player!.context = { uri: 'spotify:artist:0000000000000000000007', type: 'artist' };
    const { wrapper, rows } = await setup(
      st,
      album({
        type: 'artist',
        name: 'Test Artist',
        owner: '',
        total: 0,
        tracks: null,
        unavailable: 'restricted',
      }),
    );
    expect(wrapper.get('header').text()).toContain('Artist');
    expect(wrapper.text()).not.toContain("doesn't share");
    expect(rows()).toHaveLength(1);
    expect(rows()[0]!.text()).toContain('Sine 2');
  });

  it("lists an artist's popular tracks from the Soloist's queue, without clicks", async () => {
    const st = state();
    st.player!.context = { uri: 'spotify:artist:0000000000000000000007', type: 'artist' };
    st.soloist.snapshot = {
      loggedIn: true,
      active: true,
      deviceName: 'Test Mac',
      playing: true,
      track: track(2),
      context: {
        uri: 'spotify:list:popular-release-segments-main-roles:artist_0000000000000000000007',
        name: '',
        coverUrl: '',
      },
      positionMs: 0,
      volume: 50,
      shuffle: false,
      repeatContext: false,
      repeatTrack: false,
      upcoming: [
        { ...track(3), source: 'context' },
        { ...track(4), source: 'queue' },
        { ...track(5), source: 'autoplay' },
      ],
    };
    const { rows, posts } = await setup(
      st,
      album({
        type: 'artist',
        name: 'Test Artist',
        owner: '',
        total: 0,
        tracks: null,
        unavailable: 'restricted',
      }),
    );
    expect(rows().map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
    ]);
    await rows()[1]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);

    // The playback advances: the list keeps the track that played, and adds what comes next.
    const snap = st.soloist.snapshot!;
    const store = useSpotifyStore();
    store.state = {
      ...st,
      player: { ...st.player!, track: track(3) },
      soloist: {
        ...st.soloist,
        snapshot: { ...snap, track: track(3), upcoming: [{ ...track(6), source: 'context' }] },
      },
    };
    await flushPromises();
    expect(rows().map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
      expect.stringContaining('Sine 6'),
    ]);
  });

  it.each([
    [
      { status: 429, text: 'Spotify is busy; try again in 30 s' },
      'Spotify is busy; try again in 30 s',
    ],
    [{ status: 502, text: '' }, "The app didn't send this list's tracks."],
  ])('keeps the playing track beside a failed fetch (%#)', async (failure, message) => {
    const { wrapper, rows } = await setup(state(), failure);
    expect(wrapper.get('[role="alert"]').text()).toBe(message);
    expect(rows()).toHaveLength(1);
    expect(rows()[0]!.text()).toContain('Sine 2');
  });

  it('counts the tracks beyond the 500 it lists', async () => {
    const st = state();
    st.player!.context = { uri: 'spotify:user:listener:collection', type: 'collection' };
    const { wrapper } = await setup(
      st,
      album({ type: 'collection', name: 'Liked Songs', owner: 'Listener', total: 520 }),
    );
    const header = wrapper.get('header').text();
    expect(header).toContain('Listener · 520 tracks');
    // Only 3 of the 520 tracks are listed, so their sum would understate the list's length.
    expect(header).not.toContain('min');
    expect(wrapper.text()).toContain('and 20 more in Spotify');
  });
});

describe('SpotifyContext last played', () => {
  // Nothing plays: the page shows what played last, given by the props.
  const idle = () => state({ player: null });
  const last = (patch: Record<string, unknown> = {}) => ({
    mode: 'last',
    context: { uri: albumUri, type: 'album', name: '', coverUrl: '' },
    track: track(3),
    playedAt: new Date(Date.now() - 5 * 60_000).toISOString(),
    playable: true,
    ...patch,
  });

  it('says when it played instead of where it plays, and marks the given track', async () => {
    const { wrapper, rows } = await setup(idle(), album(), last());
    expect(wrapper.get('section').attributes('aria-label')).toBe('Last played on Spotify');
    const header = wrapper.get('header').text();
    expect(header).toContain('Test Album');
    expect(header).toContain('Last played · 5 min ago');
    expect(header).not.toContain('Playing on Spotify');
    const marked = rows().filter((r) => r.attributes('aria-current') === 'true');
    expect(marked).toHaveLength(1);
    expect(marked[0]!.text()).toContain('Sine 3');
  });

  it('hands a clicked track to the parent instead of playing it', async () => {
    const { wrapper, rows, posts } = await setup(idle(), album(), last());
    await rows()[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
    expect(wrapper.emitted('play')).toEqual([[albumUri, track(1).uri]]);
  });

  it('lists the tracks without clicks when it is not playable', async () => {
    const { wrapper, rows } = await setup(idle(), album(), last({ playable: false }));
    expect(rows()).toHaveLength(3);
    expect(rows()[0]!.attributes('role')).toBeUndefined();
    await rows()[0]!.trigger('click');
    expect(wrapper.emitted('play')).toBeUndefined();
  });

  it('heads a track from no context with the track itself', async () => {
    const t = { ...track(4), url: 'https://open.spotify.com/track/0000000000000000000004' };
    const { wrapper, fetchMock, rows } = await setup(
      idle(),
      album(),
      last({ context: null, track: t }),
    );
    expect(fetchMock.mock.calls.some(([url]) => url.startsWith('/desktop/spotify/context'))).toBe(
      false,
    );
    expect(wrapper.get('h2').text()).toBe('Sine 4');
    expect(wrapper.get('[data-testid="spotify-cover"]').attributes('href')).toBe(t.url);
    expect(rows()).toHaveLength(1);
    expect(rows()[0]!.attributes('role')).toBeUndefined();
  });

  it("names a playlist from the entry's link and name", async () => {
    const uri = 'spotify:playlist:0000000000000000000005';
    const { wrapper } = await setup(
      idle(),
      album({ uri, type: 'playlist', name: '', url: '', tracks: null, unavailable: 'restricted' }),
      last({
        context: {
          uri,
          type: 'playlist',
          name: 'Mix',
          coverUrl: '',
          url: 'https://open.spotify.com/playlist/0000000000000000000005',
        },
      }),
    );
    expect(wrapper.get('h2').text()).toBe('Mix');
    expect(wrapper.get('[data-testid="spotify-cover"]').attributes('href')).toBe(
      'https://open.spotify.com/playlist/0000000000000000000005',
    );
  });
});
