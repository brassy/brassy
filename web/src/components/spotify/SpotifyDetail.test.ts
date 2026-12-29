import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { type DOMWrapper, flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter } from 'vue-router';
import type {
  MatchQuery,
  MatchResult,
  SpotifyAlbumSummary,
  SpotifyArtistPage,
  SpotifyBrowseTarget,
  SpotifyContext as Context,
  SpotifyPage,
  SpotifyState,
  SpotifyTrack,
} from '@/api/types';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import SpotifyDetail from './SpotifyDetail.vue';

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
  id: 'listener',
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

function summary(n: number, type: SpotifyAlbumSummary['type'] = 'album'): SpotifyAlbumSummary {
  return {
    uri: `spotify:album:00000000000000000000${String(n).padStart(2, '0')}`,
    name: `Album ${n}`,
    artists: ['Test Artist'],
    coverUrl: '',
    year: '2020',
    type,
    url: '',
  };
}

const albumsPage = (
  from: number,
  to: number,
  hasMore: boolean,
  type: SpotifyAlbumSummary['type'] = 'album',
): SpotifyPage<SpotifyAlbumSummary> => ({
  items: Array.from({ length: to - from + 1 }, (_, i) => summary(from + i, type)),
  total: 12,
  hasMore,
  next: to,
});

/** What GET /library/contains answers for every URI. */
let savedAnswer = false;
/** Whether GET /library/contains fails. */
let containsFails = false;
/** What POST /api/v1/library/match answers for each item. */
let localMatch: (item: MatchQuery) => MatchResult = () => ({});
let wrapper: VueWrapper | undefined;
type Scroll = (o?: unknown) => void;
let scroll: ReturnType<typeof vi.fn<Scroll>>;
const proto = HTMLElement.prototype as { scrollIntoView: Scroll };
const original = proto.scrollIntoView;

beforeEach(() => {
  scroll = vi.fn<Scroll>();
  savedAnswer = false;
  containsFails = false;
  localMatch = () => ({});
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
  // Attached to the document, for a test of where the focus goes.
  attach = false,
  /** What GET /artist-page answers, else that the switch is off. */
  artistPage: Partial<SpotifyArtistPage> = { unavailable: 'off' },
) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const respond = (status: number, body?: unknown) =>
      Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
    // An edit of a playlist's items answers its new version.
    if (init?.method === 'PUT' || init?.method === 'DELETE') {
      if (url.endsWith('/items')) return respond(200, { snapshotId: 'snap-2' });
    }
    if (url === '/api/v1/library/match') {
      const { items } = JSON.parse(init!.body as string) as { items: MatchQuery[] };
      return respond(200, { results: items.map((it) => localMatch(it)) });
    }
    if (init?.method && init.method !== 'GET') return respond(204);
    if (url.startsWith('/desktop/spotify/library/contains')) {
      if (containsFails) return Promise.resolve(new Response('Spotify is down', { status: 502 }));
      const uris = new URL(url, 'http://localhost').searchParams.get('uris')!.split(',');
      return respond(200, { saved: uris.map(() => savedAnswer) });
    }
    if (url.startsWith('/desktop/spotify/state')) return respond(200, current);
    if (url.startsWith('/desktop/spotify/context')) {
      if ('status' in context) {
        return Promise.resolve(new Response(context.text, { status: context.status }));
      }
      return respond(200, context);
    }
    if (url.startsWith('/desktop/spotify/artist-page?')) {
      const none = { unavailable: '', tracks: [], playlists: [], featuring: [], related: [] };
      return respond(200, { ...none, ...artistPage });
    }
    if (url.startsWith('/desktop/spotify/artist-albums?')) {
      const params = new URL(url, 'http://localhost').searchParams;
      if (params.get('group') === 'single')
        return respond(200, albumsPage(21, 22, false, 'single'));
      if (params.get('group') === 'compilation')
        return respond(200, albumsPage(31, 31, false, 'compilation'));
      if (params.get('group') === 'appears_on') {
        const guest = { ...summary(41, 'compilation'), artists: ['Various Artists'] };
        return respond(200, { items: [guest], total: 1, hasMore: false, next: 1 });
      }
      return respond(
        200,
        params.get('offset') === '10' ? albumsPage(11, 12, false) : albumsPage(1, 10, true),
      );
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = current;
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['spotify', 'settings', 'album/:id', 'artist/:id'].map((path) => ({
      path: `/${path}`,
      name: path.split('/')[0],
      component: { template: '<p />' },
    })),
  });
  await router.push('/spotify');
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(SpotifyDetail, {
    props,
    attachTo: attach ? document.body : undefined,
    global: { plugins: [pinia, router, [VueQueryPlugin, { queryClient }]] },
  });
  await flushPromises();
  const rows = () => wrapper!.findAll('[data-testid="spotify-detail-row"]');
  const calls = (method: string) =>
    fetchMock.mock.calls
      .filter(([url, init]) => init?.method === method && url !== '/api/v1/library/match')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  const posts = () => calls('POST');
  return { wrapper, fetchMock, rows, posts, calls, queryClient };
}

describe('SpotifyDetail', () => {
  it('ends an album with its release date and copyrights, a missing symbol added', async () => {
    const { wrapper } = await setup(
      state(),
      album({
        releaseDate: '2001',
        copyrights: [
          { text: '2001 Example Records', type: 'C' },
          { text: '(P) 2001 Example', type: 'P' },
        ],
      }),
    );
    const lines = wrapper.findAll('[data-testid="spotify-copyrights"] p').map((p) => p.text());
    expect(lines).toEqual(['Released 2001', '© 2001 Example Records', '(P) 2001 Example']);
  });

  it('shows no copyrights for an album without any', async () => {
    const { wrapper } = await setup(state());
    expect(wrapper.find('[data-testid="spotify-copyrights"]').exists()).toBe(false);
  });

  it('marks only explicit tracks', async () => {
    const { rows } = await setup(
      state(),
      album({ tracks: [{ ...track(1), explicit: true }, track(2)] }),
    );
    const marks = rows().map((r) => r.find('[data-testid="explicit-badge"]').exists());
    expect(marks).toEqual([true, false]);
  });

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

  it('plays a clicked row, or the title button a keyboard user presses, in the album', async () => {
    const { rows, posts } = await setup(state());
    await rows()[2]!.trigger('click');
    expect(rows()[0]!.get('button[aria-label="Play Sine 1"]').text()).toBe('Sine 1');
    await rows()[0]!.get('[data-testid="spotify-detail-row-play"]').trigger('click');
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

  it("plays on the picked start device while the Soloist's paused track is shown", async () => {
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
    expect(posts()[0]![1]).toMatchObject({ deviceId: 'dev-tv' });
  });

  it("plays on the picked start device while the Soloist's paused track is shown and the Soloist isn't listed", async () => {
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
    expect(posts()[0]![1]).toMatchObject({ deviceId: 'dev-tv' });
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

  it('lists the albums of the artist that plays, with no Play button', async () => {
    const st = state();
    st.player!.context = { uri: 'spotify:artist:0000000000000000000007', type: 'artist' };
    const { wrapper } = await setup(
      st,
      album({
        uri: 'spotify:artist:0000000000000000000007',
        type: 'artist',
        name: 'Test Artist',
        owner: '',
        total: 0,
        tracks: null,
        unavailable: 'restricted',
      }),
    );
    expect(wrapper.find('[data-testid="spotify-detail-albums"]').exists()).toBe(true);
    expect(wrapper.findAll('[data-testid="spotify-detail-album"]')).toHaveLength(14);
    expect(wrapper.find('[data-testid="spotify-detail-play"]').exists()).toBe(false);
  });

  it('offers Resume, not Play, for what plays while it is paused', async () => {
    const st = state();
    st.player!.playing = false;
    const { wrapper, posts } = await setup(st);
    expect(wrapper.get('header').text()).toContain('Paused');
    expect(wrapper.find('[data-testid="spotify-detail-play"]').exists()).toBe(false);
    await wrapper.get('[data-testid="spotify-detail-resume"]').trigger('click');
    await flushPromises();
    expect(posts().some(([path]) => String(path).includes('player'))).toBe(true);
    expect(posts().some(([, body]) => body && 'contextUri' in (body as object))).toBe(false);
  });

  it('offers no Resume while what plays is playing', async () => {
    const { wrapper } = await setup(state());
    expect(wrapper.find('[data-testid="spotify-detail-resume"]').exists()).toBe(false);
  });

  describe("with the Soloist's paused track moved to another device", () => {
    const held = (uri: string) =>
      state({
        player: null,
        devices: [
          { id: 'dev-tv', name: 'TV', type: 'TV', active: false, volume: 50 },
          { id: 'dev-mac', name: 'Test Mac', type: 'Computer', active: false, volume: 50 },
        ].map((d) => ({ ...d, restricted: false, soloist: d.id === 'dev-mac' })),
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
            track: { ...track(2), uri, source: 'queue' },
            context: { uri: albumUri, name: 'Test Album', coverUrl: '' },
            positionMs: 30_000,
            volume: 70,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
          },
        },
      });

    it('resumes it there', async () => {
      const { wrapper, posts } = await setup(held(track(2).uri));
      useSpotifyStore().setStart('dev-tv');
      await flushPromises();
      await wrapper.get('[data-testid="spotify-detail-resume"]').trigger('click');
      await flushPromises();
      expect(posts()).toEqual([
        [
          '/desktop/spotify/player/play',
          { trackUri: track(2).uri, positionMs: 30_000, deviceId: 'dev-tv' },
        ],
      ]);
    });

    it("offers no Resume for an episode it can't resume", async () => {
      const { wrapper } = await setup(held('spotify:episode:0000000000000000000003'));
      expect(wrapper.find('[data-testid="spotify-detail-resume"]').exists()).toBe(true);
      useSpotifyStore().setStart('dev-tv');
      await flushPromises();
      expect(wrapper.find('[data-testid="spotify-detail-resume"]').exists()).toBe(false);
    });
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

describe('SpotifyDetail with a target', () => {
  const mac = {
    id: 'dev-mac',
    name: 'Test Mac',
    type: 'Computer',
    active: false,
    volume: 50,
    restricted: false,
    soloist: true,
  };
  /** An account with nothing playing, on a start device that takes commands. */
  const idle = () => state({ player: null, devices: [mac] });
  const target = (patch: Partial<SpotifyBrowseTarget> = {}): SpotifyBrowseTarget => ({
    type: 'album',
    uri: albumUri,
    name: 'Test Album',
    coverUrl: '',
    ...patch,
  });
  const artistUri = 'spotify:artist:0000000000000000000007';
  const artistContext = (patch: Partial<Context> = {}) =>
    album({
      uri: artistUri,
      type: 'artist',
      name: 'Test Artist',
      owner: '',
      total: 0,
      tracks: null,
      unavailable: 'restricted',
      ...patch,
    });
  const cards = (w: VueWrapper) => w.findAll('[data-testid="spotify-detail-album"]');
  const playUri = 'spotify:playlist:0000000000000000000009';
  const play = (w: VueWrapper) => w.find('[data-testid="spotify-detail-play"]');

  afterEach(() => useSpotifyBrowse().clear());

  it.each([false, true])(
    'shows no Play button on an opened item that is the playing context (paused: %s)',
    async (paused) => {
      const st = state();
      st.player!.playing = !paused;
      const { wrapper } = await setup(st, album(), { target: target() });
      expect(wrapper.get('header').text()).toContain('Playing on Spotify');
      expect(play(wrapper).exists()).toBe(false);
      expect(wrapper.find('[data-testid="spotify-detail-resume"]').exists()).toBe(paused);
    },
  );

  it('plays an opened item that is not the playing context from its Play button', async () => {
    const st = state();
    st.player!.context = { uri: playUri, type: 'playlist' };
    const { wrapper, posts } = await setup(st, album(), { target: target() });
    await play(wrapper).trigger('click');
    await flushPromises();
    expect(posts()).toEqual([['/desktop/spotify/player/play', { contextUri: albumUri }]]);
  });

  it("opens an album's artist from its header", async () => {
    const { wrapper } = await setup(idle(), album({ owner: 'Owner Name' }), {
      target: target({ artists: ['Header Artist'], artistUris: [artistUri] }),
    });
    const line = wrapper.get('[data-testid="spotify-detail-artists"]');
    expect(wrapper.get('header').text()).not.toContain('Owner Name');
    expect(wrapper.get('header').text()).toContain('Header Artist · 3 tracks');
    await line.get('[data-testid="spotify-artist-link"]').trigger('click');
    expect(useSpotifyBrowse().current.value).toEqual({
      type: 'artist',
      uri: artistUri,
      name: 'Header Artist',
      coverUrl: '',
    });
  });

  it.each([
    ['collection', 'spotify:user:test:collection', 'rounded-lg'],
    ['playlist', playUri, 'rounded-lg'],
    ['artist', artistUri, 'rounded-full'],
    ['album', albumUri, 'rounded-lg'],
  ] as const)('shows an icon for a coverless %s', async (type, uri, shape) => {
    const { wrapper } = await setup(
      idle(),
      album({ uri, type, coverUrl: '', tracks: type === 'artist' ? null : [track(1)] }),
      { target: target({ type, uri }) },
    );
    const cover = wrapper.get('[data-testid="spotify-cover"]');
    expect(cover.find('img').exists()).toBe(false);
    expect(cover.find(`[data-testid="spotify-cover-icon-${type}"]`).exists()).toBe(true);
    expect(cover.classes()).toContain(shape);
  });

  it('lists the tracks of an opened album and names the section after it', async () => {
    const { wrapper, fetchMock, rows } = await setup(idle(), album({ name: 'Opened Album' }), {
      target: target({ name: 'Opened Album' }),
    });
    expect(fetchMock.mock.calls.map(([url]) => url)).toContain(
      `/desktop/spotify/context?uri=${encodeURIComponent(albumUri)}`,
    );
    expect(wrapper.get('section').attributes('aria-label')).toBe('Opened Album');
    expect(wrapper.get('h2').text()).toBe('Opened Album');
    expect(rows().map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 1'),
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
    ]);
  });

  it('plays a clicked row inside the opened album, and Play from its start', async () => {
    const { wrapper, rows, posts } = await setup(idle(), album(), { target: target() });
    await rows()[1]!.trigger('click');
    await wrapper.get('[data-testid="spotify-detail-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: albumUri, offsetUri: track(2).uri, deviceId: 'dev-mac' },
      ],
      ['/desktop/spotify/player/play', { contextUri: albumUri, deviceId: 'dev-mac' }],
    ]);
  });

  it('opens Liked Songs as a collection', async () => {
    const likedUri = 'spotify:user:test:collection';
    const { wrapper, rows, posts } = await setup(
      idle(),
      album({ uri: likedUri, type: 'collection', name: 'Liked Songs', owner: 'Listener' }),
      { target: target({ type: 'collection', uri: likedUri, name: 'Liked Songs' }) },
    );
    expect(wrapper.get('h2').text()).toBe('Liked Songs');
    expect(wrapper.get('header p').text()).toBe('Liked Songs');
    await rows()[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: likedUri, offsetUri: track(1).uri, deviceId: 'dev-mac' },
      ],
    ]);
  });

  it('opens a playlist like an album', async () => {
    const { wrapper, rows, posts } = await setup(
      idle(),
      album({ uri: playUri, type: 'playlist', name: 'Test Playlist', owner: 'Listener' }),
      { target: target({ type: 'playlist', uri: playUri, name: 'Test Playlist' }) },
    );
    expect(wrapper.get('h2').text()).toBe('Test Playlist');
    expect(wrapper.get('header p').text()).toBe('Playlist');
    expect(rows()).toHaveLength(3);
    await rows()[1]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: playUri, offsetUri: track(2).uri, deviceId: 'dev-mac' },
      ],
    ]);
  });

  it('marks the playing track of an opened album that is not the playing context', async () => {
    const st = state();
    st.player!.context = { uri: 'spotify:playlist:0000000000000000000009', type: 'playlist' };
    const { rows } = await setup(st, album(), { target: target() });
    expect(rows().map((r) => r.attributes('aria-current'))).toEqual([undefined, 'true', undefined]);
  });

  it('says nothing of playing, and does not scroll, for an item that is not what plays', async () => {
    const st = state();
    st.player!.context = { uri: playUri, type: 'playlist' };
    const { wrapper } = await setup(st, album(), { target: target() });
    expect(wrapper.text()).not.toContain('Playing on Spotify');
    expect(scroll).not.toHaveBeenCalled();
  });

  it('says it is playing, and scrolls to the track, when the item is what plays', async () => {
    const { wrapper } = await setup(state(), album(), { target: target() });
    expect(wrapper.get('header').text()).toContain('Playing on Spotify · Living room');
    expect(scroll).toHaveBeenCalledTimes(1);
  });

  it('does not show the playing track alone for an opened item with no list', async () => {
    const st = state();
    st.player!.context = { uri: playUri, type: 'playlist' };
    const { wrapper, rows } = await setup(st, album({ tracks: [], total: 0 }), {
      target: target(),
    });
    expect(wrapper.text()).toContain('Spotify lists no tracks for this album.');
    expect(rows()).toHaveLength(0);
  });

  it('shows no Play button and no row buttons on a restricted device', async () => {
    const st = state();
    const p = st.player!;
    p.device!.restricted = true;
    p.context = null;
    const { wrapper, rows, posts } = await setup(st, album(), { target: target() });
    expect(wrapper.find('[data-testid="spotify-detail-play"]').exists()).toBe(false);
    await rows()[0]!.trigger('click');
    expect(posts()).toEqual([]);
  });

  it('asks to allow access again when a scope is missing', async () => {
    const { wrapper, rows } = await setup(
      idle(),
      album({ tracks: null, unavailable: 'reconnect' }),
      { target: target() },
    );
    expect(wrapper.find('[data-testid="spotify-allow-access"]').exists()).toBe(true);
    expect(rows()).toHaveLength(0);
  });

  it("says Spotify keeps the list's tracks when restricted", async () => {
    const { wrapper, rows } = await setup(
      idle(),
      album({ tracks: null, unavailable: 'restricted' }),
      { target: target() },
    );
    expect(wrapper.text()).toContain("Spotify doesn't share this list's tracks with apps.");
    expect(rows()).toHaveLength(0);
  });

  it("lists an artist's albums, singles, compilations and appearances apart, fetches more, and plays the artist", async () => {
    const { wrapper, fetchMock, posts } = await setup(idle(), artistContext(), {
      target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }),
    });
    const urls = () =>
      fetchMock.mock.calls
        .map(([u]) => u)
        .filter((u) => u.startsWith('/desktop/spotify/artist-albums?'));
    const base = '/desktop/spotify/artist-albums?id=0000000000000000000007';
    expect(urls()).toEqual([
      `${base}&group=album`,
      `${base}&group=single`,
      `${base}&group=compilation`,
      `${base}&group=appears_on`,
    ]);
    const group = (g: string) =>
      wrapper
        .get(`[data-testid="spotify-detail-group-${g}"]`)
        .findAll('[data-testid="spotify-detail-album"]');
    const albums = () => group('album');
    const singles = () => group('single');
    expect(albums()).toHaveLength(10);
    expect(singles()).toHaveLength(2);
    expect(singles()[0]!.text()).not.toContain('Single');
    // The compilations list needs no label; an appearance names whose release it is.
    expect(group('compilation')[0]!.text()).not.toContain('Compilation');
    expect(group('appears_on')[0]!.text()).toContain('Various Artists');
    await wrapper.get('[data-testid="spotify-detail-more"]').trigger('click');
    await flushPromises();
    expect(urls()[4]).toBe(`${base}&group=album&offset=10`);
    expect(albums()).toHaveLength(12);
    expect(wrapper.find('[data-testid="spotify-detail-more"]').exists()).toBe(false);

    await wrapper.get('[data-testid="spotify-detail-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', { contextUri: artistUri, deviceId: 'dev-mac' }],
    ]);
  });

  it("takes an artist's image and name from its context when opened from a name", async () => {
    const { wrapper } = await setup(
      idle(),
      artistContext({ name: 'Black Sabbath', coverUrl: 'https://img.example/artist.jpg' }),
      { target: target({ type: 'artist', uri: artistUri, name: 'Artist' }) },
    );
    expect(wrapper.get('[data-testid="spotify-cover"] img').attributes('src')).toBe(
      'https://img.example/artist.jpg',
    );
    expect(wrapper.get('h2').text()).toBe('Black Sabbath');
  });

  it('offers no albums of an artist without an account', async () => {
    const { wrapper, fetchMock } = await setup(
      state({ account: { ...account, connected: false }, player: null }),
      artistContext(),
      { target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }) },
    );
    expect(wrapper.find('[data-testid="spotify-detail-albums"]').exists()).toBe(false);
    expect(fetchMock.mock.calls.map(([u]) => u)).not.toContainEqual(
      expect.stringContaining('artist-albums'),
    );
  });

  it("lists an artist's popular tracks above its albums, and a click plays on from there", async () => {
    const { wrapper, fetchMock, rows, posts } = await setup(
      idle(),
      artistContext(),
      { target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }) },
      false,
      {
        tracks: [
          { ...track(1), album: '' },
          { ...track(2), album: '' },
          { ...track(3), album: '' },
        ],
      },
    );
    expect(fetchMock.mock.calls.map(([u]) => u)).toContain(
      '/desktop/spotify/artist-page?id=0000000000000000000007',
    );
    expect(rows().map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 1'),
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
    ]);
    const html = wrapper.html();
    expect(html.indexOf('Popular')).toBeLessThan(html.indexOf('spotify-detail-albums'));
    await rows()[1]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { trackUri: track(2).uri, nextUris: [track(3).uri], deviceId: 'dev-mac' },
      ],
    ]);
    expect(useSpotifyBrowse().current.value).toBeUndefined();
  });

  it('opens the artist that plays when a click starts one of its popular tracks', async () => {
    const st = state();
    st.player!.context = { uri: artistUri, type: 'artist' };
    const { rows } = await setup(st, artistContext(), {}, false, { tracks: [track(1), track(2)] });
    await rows()[0]!.trigger('click');
    expect(useSpotifyBrowse().current.value).toMatchObject({ type: 'artist', uri: artistUri });
  });

  it("shows an artist's playlists and related artists under its albums, and opens them", async () => {
    const list = (n: number, name: string, owner: string) => ({
      uri: `spotify:playlist:p${n}`,
      name,
      coverUrl: '',
      owner,
      ownerId: '',
      spotifyOwned: owner === 'Spotify',
      collaborative: false,
      writable: false,
      total: 0,
      url: '',
    });
    const other = { uri: 'spotify:artist:c', name: 'Other Artist', coverUrl: '', url: '' };
    const { wrapper, posts } = await setup(
      idle(),
      artistContext(),
      { target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }) },
      false,
      {
        playlists: [list(1, 'Picks', 'Test Artist')],
        featuring: [list(2, 'This Is Test Artist', 'Spotify')],
        related: [other],
      },
    );
    const group = (id: string) => wrapper.get(`[data-testid="spotify-artist-${id}"]`);
    expect(group('playlists').text()).toContain('Picks');
    expect(group('featuring').text()).toContain('Featuring Test Artist');
    expect(group('related').text()).toContain('Other Artist');
    const html = wrapper.html();
    expect(html.indexOf('spotify-detail-albums')).toBeLessThan(html.indexOf('Fans also like'));

    await group('featuring').get('[data-testid="spotify-album-play"]').trigger('click');
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/player/play', { contextUri: 'spotify:playlist:p2', deviceId: 'dev-mac' }],
    ]);
    const { current } = useSpotifyBrowse();
    await group('playlists').get('[data-testid="spotify-artist-card"]').trigger('click');
    expect(current.value).toMatchObject({ type: 'playlist', uri: 'spotify:playlist:p1' });
    await group('related').get('[data-testid="spotify-artist-card"]').trigger('click');
    expect(current.value).toMatchObject({ type: 'artist', uri: other.uri });
  });

  it("leaves out an artist's playlists and related artists when there are none", async () => {
    const { wrapper } = await setup(idle(), artistContext(), {
      target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }),
    });
    expect(wrapper.text()).not.toContain('Fans also like');
    expect(wrapper.text()).not.toContain('Featuring');
    expect(wrapper.text()).not.toContain('Artist playlists');
  });

  it("asks for no artist page on a playlist's page", async () => {
    const { fetchMock } = await setup(state());
    expect(fetchMock.mock.calls.map(([u]) => u)).not.toContainEqual(
      expect.stringContaining('artist-page'),
    );
  });

  it('shows no track list for an artist that does not play', async () => {
    const { rows, wrapper } = await setup(idle(), artistContext(), {
      target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }),
    });
    expect(rows()).toHaveLength(0);
    expect(wrapper.text()).not.toContain('Playing on Spotify');
    expect(cards(wrapper)).toHaveLength(14);
  });

  it("shows the Soloist's popular tracks above the albums of an artist that plays", async () => {
    const st = state();
    st.player!.context = { uri: artistUri, type: 'artist' };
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
      upcoming: [{ ...track(3), source: 'context' }],
    };
    const { wrapper, rows } = await setup(st, artistContext(), {
      target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }),
    });
    expect(rows().map((r) => r.text())).toEqual([
      expect.stringContaining('Sine 2'),
      expect.stringContaining('Sine 3'),
    ]);
    expect(cards(wrapper)).toHaveLength(14);
    const order = wrapper.html();
    expect(order.indexOf('spotify-detail-tracks')).toBeLessThan(
      order.indexOf('spotify-detail-albums'),
    );
  });
  describe('the album of each track', () => {
    const albumTwo = 'spotify:album:0000000000000000000002';
    const listOf = (type: 'playlist' | 'collection' | 'album', tracks: SpotifyTrack[]) => {
      const uri = type === 'collection' ? 'spotify:user:test:collection' : playUri;
      return {
        context: album({ uri, type, tracks, total: tracks.length }),
        props: { target: target({ type, uri, name: 'Mix' }) },
      };
    };
    const mixed = () => [
      { ...track(1), album: 'First Album', albumUri },
      { ...track(2), album: 'Second Album', albumUri: albumTwo },
      { ...track(3), album: 'Plain Album' },
    ];
    const cell = (row: Pick<DOMWrapper<Element>, 'find'>) =>
      row.find('[data-testid="spotify-detail-row-album"]');
    const inline = (row: Pick<DOMWrapper<Element>, 'find'>) =>
      row.find('[data-testid="spotify-detail-row-album-inline"]');

    it.each(['playlist', 'collection'] as const)(
      'shows the album in a column and in the subtitle, under a heading row, in %s',
      async (type) => {
        const { context, props } = listOf(type, mixed());
        const { wrapper, rows } = await setup(idle(), context, props);
        expect(rows().map((r) => cell(r).text())).toEqual([
          'First Album',
          'Second Album',
          'Plain Album',
        ]);
        expect(rows().map((r) => inline(r).text())).toEqual([
          '· First Album',
          '· Second Album',
          '· Plain Album',
        ]);
        expect(wrapper.get('[data-testid="spotify-detail-heading"]').text()).toMatch(
          /#\s*Title\s*Album\s*Duration/,
        );
      },
    );

    it("opens a row's album from its link without playing the row", async () => {
      const { context, props } = listOf('playlist', mixed());
      const { rows, posts } = await setup(idle(), context, props);
      const link = cell(rows()[1]!).get('[data-testid="spotify-album-link"]');
      await link.trigger('click');
      await link.trigger('keydown.enter');
      await flushPromises();
      expect(useSpotifyBrowse().current.value).toMatchObject({
        type: 'album',
        uri: albumTwo,
        name: 'Second Album',
      });
      expect(posts()).toEqual([]);
    });

    it('shows the full title on hover', async () => {
      const { context, props } = listOf('playlist', mixed());
      const { rows } = await setup(idle(), context, props);
      expect(rows()[0]!.get('[title]').attributes('title')).toBe('Sine 1');
    });

    it('shows an album without a URI as text', async () => {
      const { context, props } = listOf('playlist', mixed());
      const { rows } = await setup(idle(), context, props);
      expect(cell(rows()[2]!).text()).toBe('Plain Album');
      expect(cell(rows()[2]!).find('[data-testid="spotify-album-link"]').exists()).toBe(false);
      expect(inline(rows()[2]!).find('[data-testid="spotify-album-link"]').exists()).toBe(false);
    });

    it('leaves no dangling dot for a track with no album or no artists', async () => {
      const { context, props } = listOf('playlist', [
        { ...track(1), album: '' },
        { ...track(2), artists: [] },
      ]);
      const { rows } = await setup(idle(), context, props);
      expect(inline(rows()[0]!).exists()).toBe(false);
      expect(cell(rows()[0]!).text()).toBe('');
      expect(rows()[0]!.text()).not.toContain('·');
      expect(inline(rows()[1]!).text()).toBe('Test Album');
    });

    it('shows no album for an episode', async () => {
      const { context, props } = listOf('playlist', [
        { ...track(1), uri: 'spotify:episode:0000000000000000000001', album: 'The Show' },
      ]);
      const { rows } = await setup(idle(), context, props);
      expect(cell(rows()[0]!).text()).toBe('');
      expect(inline(rows()[0]!).exists()).toBe(false);
      expect(rows()[0]!.text()).not.toContain('The Show');
    });

    it('shows no heading, column or album in the subtitle on an album page', async () => {
      const { context, props } = listOf('album', mixed());
      const { wrapper, rows } = await setup(idle(), context, props);
      expect(wrapper.find('[data-testid="spotify-detail-heading"]').exists()).toBe(false);
      for (const r of rows()) {
        expect(cell(r).exists()).toBe(false);
        expect(inline(r).exists()).toBe(false);
      }
    });

    it("shows the album of an artist's popular tracks as text", async () => {
      const st = state();
      st.player!.context = { uri: artistUri, type: 'artist' };
      st.soloist.snapshot = {
        loggedIn: true,
        active: true,
        deviceName: 'Test Mac',
        playing: true,
        track: { ...track(2), album: 'Popular Album' },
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
        upcoming: [{ ...track(3), album: 'Other Album', source: 'context' }],
      };
      const { wrapper, rows } = await setup(st, artistContext());
      expect(rows().map((r) => cell(r).text())).toEqual(['Popular Album', 'Other Album']);
      expect(wrapper.find('[data-testid="spotify-detail-heading"]').exists()).toBe(true);
      expect(wrapper.find('[data-testid="spotify-album-link"]').exists()).toBe(false);
    });

    it('shows the album of the lone playing track, without a heading', async () => {
      const st = state();
      st.player!.context = { uri: playUri, type: 'playlist' };
      st.player!.track = { ...track(2), album: 'Lone Album', albumUri };
      const { wrapper, rows } = await setup(
        st,
        album({
          uri: playUri,
          type: 'playlist',
          tracks: null,
          total: 0,
          unavailable: 'restricted',
        }),
      );
      expect(rows()).toHaveLength(1);
      expect(cell(rows()[0]!).text()).toBe('Lone Album');
      expect(inline(rows()[0]!).text()).toBe('· Lone Album');
      expect(rows()[0]!.get('p').attributes('title')).toBe('Sine 2');
      expect(wrapper.find('[data-testid="spotify-detail-heading"]').exists()).toBe(false);
      await cell(rows()[0]!).get('[data-testid="spotify-album-link"]').trigger('click');
      expect(useSpotifyBrowse().current.value).toMatchObject({ uri: albumUri });
    });
  });

  describe('the track menu', () => {
    const menu = (r: Pick<DOMWrapper<Element>, 'find'>) =>
      r.find('[data-testid="spotify-row-menu"]');
    const playlist = 'spotify:playlist:0000000000000000000005';
    const inPlaylist = (tracks: SpotifyTrack[]) => {
      const st = state();
      st.player!.context = { uri: playlist, type: 'playlist' };
      return { st, ctx: album({ uri: playlist, type: 'playlist', tracks, total: tracks.length }) };
    };

    it('puts a button on every row of the list, and on the lone playing row', async () => {
      const { rows } = await setup(state());
      expect(rows().map((r) => menu(r).exists())).toEqual([true, true, true]);
      const st = state();
      st.player!.context = { uri: playlist, type: 'playlist' };
      wrapper?.unmount();
      const lone = await setup(
        st,
        album({ type: 'playlist', tracks: null, unavailable: 'restricted' }),
      );
      expect(lone.rows().map((r) => menu(r).exists())).toEqual([true]);
    });

    it('shows no button without an account', async () => {
      const st = state({
        account: { ...account, connected: false },
        soloist: {
          ...state().soloist,
          mode: 'launch',
          state: 'ready',
          snapshot: {
            loggedIn: true,
            active: true,
            deviceName: 'Test Mac',
            playing: true,
            track: track(2),
            context: { uri: albumUri, name: 'Test Album', coverUrl: '' },
            positionMs: 0,
            volume: 50,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
            upcoming: [],
          },
        },
      });
      const { wrapper } = await setup(st);
      expect(wrapper.find('[data-testid="spotify-row-menu"]').exists()).toBe(false);
    });

    it('shows no button on a local file, and no Save on an episode', async () => {
      const episode = 'spotify:episode:0000000000000000000001';
      const { st, ctx } = inPlaylist([
        { ...track(1), uri: 'spotify:local:a:b:c:1' },
        { ...track(2), uri: episode },
        track(3),
      ]);
      const { rows } = await setup(st, ctx);
      expect(menu(rows()[0]!).exists()).toBe(false);
      await menu(rows()[1]!).trigger('click');
      await menu(rows()[2]!).trigger('click');
      await flushPromises();
      expect(
        rows()[1]!
          .findAll('[role="menuitem"]')
          .map((i) => i.text()),
      ).toEqual(['Add to queue', 'Add to playlist…']);
      expect(
        rows()[2]!
          .findAll('[role="menuitem"]')
          .map((i) => i.text()),
      ).toContain('Save to Liked Songs');
    });

    it('opens without playing the row, and a click in the menu does not play it', async () => {
      const { rows, posts, calls } = await setup(state());
      await menu(rows()[0]!).trigger('click');
      await flushPromises();
      expect(rows()[0]!.find('[role="menu"]').exists()).toBe(true);
      const item = rows()[0]!.get('[data-testid="spotify-row-menu-queue"]');
      await rows()[0]!.get('[role="menu"]').trigger('click');
      expect(posts()).toEqual([]);
      await item.trigger('click');
      await flushPromises();
      expect(posts()).toEqual([['/desktop/spotify/queue', { uri: track(1).uri }]]);
      expect(calls('PUT')).toEqual([]);
    });

    it('opens Add to playlist in a dialog whose clicks do not play the row', async () => {
      const { rows, posts } = await setup(state());
      await menu(rows()[0]!).trigger('click');
      await flushPromises();
      await rows()[0]!.get('[data-testid="spotify-row-menu-playlist"]').trigger('click');
      await flushPromises();
      const dialog = document.body.querySelector('dialog')!;
      expect(dialog.getAttribute('aria-label')).toBe('Add “Sine 1” to a playlist');
      expect(rows()[0]!.element.contains(dialog)).toBe(false);
      dialog.querySelector('h2')!.click();
      await flushPromises();
      expect(posts()).toEqual([]);
    });

    it('acts on the URI a relinked track was listed as', async () => {
      const relinked = { ...track(9), linkedFrom: track(2).uri };
      const { rows, posts } = await setup(
        state(),
        album({ tracks: [track(1), relinked, track(3)] }),
      );
      await menu(rows()[1]!).trigger('click');
      await flushPromises();
      await rows()[1]!.get('[data-testid="spotify-row-menu-queue"]').trigger('click');
      await flushPromises();
      expect(posts()).toEqual([['/desktop/spotify/queue', { uri: track(2).uri }]]);
    });

    it('refreshes Liked Songs after a save', async () => {
      const { rows, queryClient, fetchMock } = await setup(state());
      queryClient.setQueryData(['spotify-context', 'spotify:user:someone:collection'], {});
      queryClient.setQueryData(['spotify-context', albumUri + 'x'], {});
      await menu(rows()[0]!).trigger('click');
      await flushPromises();
      await rows()[0]!.get('[data-testid="spotify-row-menu-save"]').trigger('click');
      await flushPromises();
      expect(
        queryClient.getQueryState(['spotify-context', 'spotify:user:someone:collection'])
          ?.isInvalidated,
      ).toBe(true);
      expect(queryClient.getQueryState(['spotify-context', albumUri + 'x'])?.isInvalidated).toBe(
        false,
      );
      expect(fetchMock).toHaveBeenCalled();
    });

    it('still plays a row clicked, and leaves the album grid five columns wide', async () => {
      const { st, ctx } = inPlaylist([track(1), track(2)]);
      const { wrapper, rows, posts } = await setup(st, ctx);
      await rows()[1]!.trigger('click');
      await flushPromises();
      expect(posts()).toEqual([
        ['/desktop/spotify/player/play', { contextUri: playlist, offsetUri: track(2).uri }],
      ]);
      const heading = wrapper.get('[data-testid="spotify-detail-heading"]');
      expect(heading.element.children).toHaveLength(5);
      for (const r of rows()) expect(r.element.children).toHaveLength(5);
      expect(heading.classes().join(' ')).toContain('3.5rem_2rem]');
    });
  });

  describe('header button', () => {
    const likedUri = 'spotify:user:test:collection';
    const keepButton = (w: VueWrapper) => w.find('[data-testid="spotify-detail-keep"]');
    const playlistCtx = (patch: Partial<Context> = {}) =>
      album({
        uri: playUri,
        type: 'playlist',
        name: 'Test Playlist',
        ownerId: 'someone',
        ...patch,
      });
    const open = (type: 'playlist' | 'collection', uri: string) =>
      target({ type, uri, name: 'Opened' });
    const failPuts = (fetchMock: Awaited<ReturnType<typeof setup>>['fetchMock']) => {
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        init?.method
          ? Promise.resolve(new Response('Reconnect Spotify to allow this', { status: 409 }))
          : real(url, init),
      );
    };

    it('saves an album from a heart, and removes it again', async () => {
      const { wrapper, fetchMock, calls, queryClient } = await setup(idle(), album(), {
        target: target(),
      });
      expect(String(fetchMock.mock.calls.map(([u]) => u))).toContain(
        `/desktop/spotify/library/contains?uris=${encodeURIComponent(albumUri)}`,
      );
      const btn = keepButton(wrapper);
      expect(btn.attributes('aria-label')).toBe('Save album');
      expect(btn.attributes('aria-pressed')).toBe('false');
      queryClient.setQueryData(['spotify-saved-albums'], {});
      await btn.trigger('click');
      expect(btn.attributes('aria-pressed')).toBe('true');
      await flushPromises();
      expect(calls('PUT')).toEqual([['/desktop/spotify/library', { uris: [albumUri] }]]);
      expect(btn.attributes('aria-label')).toBe('Remove album from library');
      expect(queryClient.getQueryState(['spotify-saved-albums'])?.isInvalidated).toBe(true);
      expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Album saved']);
      await btn.trigger('click');
      await flushPromises();
      expect(calls('DELETE')).toEqual([['/desktop/spotify/library', { uris: [albumUri] }]]);
      expect(btn.attributes('aria-pressed')).toBe('false');
    });

    it('shows a saved album as saved', async () => {
      savedAnswer = true;
      const { wrapper } = await setup(idle(), album(), { target: target() });
      expect(keepButton(wrapper).attributes('aria-pressed')).toBe('true');
    });

    it('follows an artist, by its canonical URI', async () => {
      const { wrapper, calls, queryClient } = await setup(idle(), artistContext(), {
        target: target({ type: 'artist', uri: 'spotify:list:abc:artist_0000000000000000000007' }),
      });
      queryClient.setQueryData(['spotify-playlists'], {});
      queryClient.setQueryData(['spotify-followed-artists'], {});
      const btn = keepButton(wrapper);
      expect(btn.text()).toBe('Follow');
      await btn.trigger('click');
      await flushPromises();
      expect(calls('PUT')).toEqual([['/desktop/spotify/library', { uris: [artistUri] }]]);
      expect(queryClient.getQueryState(['spotify-followed-artists'])?.isInvalidated).toBe(true);
      expect(btn.text()).toBe('Following');
      expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Following']);
      expect(queryClient.getQueryState(['spotify-playlists'])?.isInvalidated).toBe(false);
      queryClient.setQueryData(['spotify-followed-artists'], {});
      await btn.trigger('click');
      await flushPromises();
      expect(calls('DELETE')).toEqual([['/desktop/spotify/library', { uris: [artistUri] }]]);
      expect(btn.text()).toBe('Follow');
      expect(queryClient.getQueryState(['spotify-followed-artists'])?.isInvalidated).toBe(true);
    });

    it("follows a playlist the account doesn't own, by its canonical URI", async () => {
      const { wrapper, calls, queryClient } = await setup(idle(), playlistCtx(), {
        target: open('playlist', 'spotify:user:someone:playlist:0000000000000000000009'),
      });
      queryClient.setQueryData(['spotify-playlists'], {});
      const btn = keepButton(wrapper);
      expect(btn.text()).toBe('Follow');
      await btn.trigger('click');
      await flushPromises();
      expect(calls('PUT')).toEqual([['/desktop/spotify/library', { uris: [playUri] }]]);
      expect(queryClient.getQueryState(['spotify-playlists'])?.isInvalidated).toBe(true);
      await btn.trigger('click');
      await flushPromises();
      expect(calls('DELETE')).toEqual([['/desktop/spotify/library', { uris: [playUri] }]]);
    });

    it('has no button on Liked Songs or a playlist the account owns', async () => {
      const liked = await setup(
        idle(),
        album({ uri: likedUri, type: 'collection', name: 'Liked Songs' }),
        { target: open('collection', likedUri) },
      );
      expect(keepButton(liked.wrapper).exists()).toBe(false);
      expect(liked.fetchMock.mock.calls.map(([u]) => String(u)).join()).not.toContain(
        'library/contains',
      );
      const own = await setup(idle(), playlistCtx({ ownerId: 'listener' }), {
        target: open('playlist', playUri),
      });
      expect(keepButton(own.wrapper).exists()).toBe(false);
      expect(own.fetchMock.mock.calls.map(([u]) => String(u)).join()).not.toContain(
        'library/contains',
      );
    });

    it('waits for the account id before offering to follow a playlist', async () => {
      const { wrapper } = await setup(
        state({ player: null, devices: [mac], account: { ...account, id: '' } }),
        playlistCtx({ ownerId: 'listener' }),
        { target: open('playlist', playUri) },
      );
      expect(keepButton(wrapper).exists()).toBe(false);
    });

    it('toasts a failed read of the saved state and leaves the button disabled', async () => {
      containsFails = true;
      const { wrapper } = await setup(idle(), album(), { target: target() });
      expect(keepButton(wrapper).attributes('disabled')).toBeDefined();
      expect(useToastsStore().toasts).toMatchObject([
        { message: 'Spotify is down', kind: 'error' },
      ]);
    });

    it('stays quiet when a refresh of a known saved state fails', async () => {
      savedAnswer = true;
      const { wrapper, queryClient } = await setup(idle(), album(), { target: target() });
      containsFails = true;
      await queryClient.refetchQueries({ queryKey: ['spotify-library', albumUri] });
      await flushPromises();
      expect(useToastsStore().toasts).toEqual([]);
      expect(keepButton(wrapper).attributes('disabled')).toBeUndefined();
      expect(keepButton(wrapper).attributes('aria-pressed')).toBe('true');
    });

    it('has no button without an account', async () => {
      const { wrapper } = await setup(
        state({ account: { ...account, connected: false }, player: null }),
        album(),
        { target: target() },
      );
      expect(keepButton(wrapper).exists()).toBe(false);
    });

    it('puts the button back and toasts the error when Spotify refuses', async () => {
      const { wrapper, fetchMock, queryClient } = await setup(idle(), album(), {
        target: target(),
      });
      queryClient.setQueryData(['spotify-saved-albums'], {});
      failPuts(fetchMock);
      const btn = keepButton(wrapper);
      await btn.trigger('click');
      await flushPromises();
      expect(btn.attributes('aria-pressed')).toBe('false');
      expect(useToastsStore().toasts).toMatchObject([
        { message: 'Reconnect Spotify to allow this', kind: 'error' },
      ]);
      expect(queryClient.getQueryState(['spotify-saved-albums'])?.isInvalidated).toBe(false);
    });
  });

  describe('a show', () => {
    const showUri = 'spotify:show:0000000000000000000005';
    const episode = (n: number): SpotifyTrack => ({
      uri: `spotify:episode:00000000000000000000${String(n).padStart(2, '0')}`,
      name: `Episode ${n}`,
      artists: ['Test Show'],
      album: 'Test Show',
      coverUrl: '',
      durationMs: 1_800_000,
      url: '',
    });
    const showContext = (patch: Partial<Context> = {}) =>
      album({
        uri: showUri,
        type: 'show',
        name: 'Test Show',
        owner: '',
        total: 2,
        tracks: [episode(2), episode(1)],
        ...patch,
      });
    const open = () => target({ type: 'show', uri: showUri, name: 'Test Show' });
    const keepButton = (w: VueWrapper) => w.find('[data-testid="spotify-detail-keep"]');

    it('lists the episodes under a Show header with their count and no owner', async () => {
      const { wrapper, rows } = await setup(idle(), showContext(), { target: open() });
      expect(wrapper.get('header p').text()).toBe('Show');
      expect(wrapper.get('h2').text()).toBe('Test Show');
      expect(wrapper.get('header').text()).toContain('2 episodes');
      expect(wrapper.get('header').text()).not.toContain('tracks');
      expect(rows().map((r) => r.find('button').text())).toEqual(['Episode 2', 'Episode 1']);
      expect(rows()[0]!.text()).not.toContain('Test Show');
    });

    it('plays a clicked episode alone, not in the show', async () => {
      const { rows, posts } = await setup(idle(), showContext(), { target: open() });
      await rows()[1]!.trigger('click');
      await flushPromises();
      expect(posts()).toEqual([
        ['/desktop/spotify/player/play', { trackUri: episode(1).uri, deviceId: 'dev-mac' }],
      ]);
    });

    it('plays the first episode from Play', async () => {
      const { wrapper, posts } = await setup(idle(), showContext(), { target: open() });
      await play(wrapper).trigger('click');
      await flushPromises();
      expect(posts()).toEqual([
        ['/desktop/spotify/player/play', { trackUri: episode(2).uri, deviceId: 'dev-mac' }],
      ]);
    });

    it('offers no Play for a show with no episodes', async () => {
      const { wrapper } = await setup(idle(), showContext({ total: 0, tracks: [] }), {
        target: open(),
      });
      expect(play(wrapper).exists()).toBe(false);
      expect(wrapper.text()).toContain('Spotify lists no episodes for this show.');
    });

    it('saves a show from a heart, refetching the saved shows, and removes it again', async () => {
      const { wrapper, calls, queryClient } = await setup(idle(), showContext(), {
        target: open(),
      });
      queryClient.setQueryData(['spotify-saved-shows'], {});
      const btn = keepButton(wrapper);
      expect(btn.attributes('aria-label')).toBe('Save show');
      await btn.trigger('click');
      await flushPromises();
      expect(calls('PUT')).toEqual([['/desktop/spotify/library', { uris: [showUri] }]]);
      expect(btn.attributes('aria-label')).toBe('Remove show from library');
      expect(queryClient.getQueryState(['spotify-saved-shows'])?.isInvalidated).toBe(true);
      expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Show saved']);
      await btn.trigger('click');
      await flushPromises();
      expect(calls('DELETE')).toEqual([['/desktop/spotify/library', { uris: [showUri] }]]);
      expect(useToastsStore().toasts.map((t) => t.message)).toContain('Show removed from library');
    });

    it('puts the heart back when Spotify refuses', async () => {
      const { wrapper, fetchMock, queryClient } = await setup(idle(), showContext(), {
        target: open(),
      });
      queryClient.setQueryData(['spotify-saved-shows'], {});
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        init?.method && init.method !== 'GET'
          ? Promise.resolve(new Response('Reconnect Spotify to allow this', { status: 409 }))
          : real(url, init),
      );
      const btn = keepButton(wrapper);
      await btn.trigger('click');
      await flushPromises();
      expect(btn.attributes('aria-pressed')).toBe('false');
      expect(queryClient.getQueryState(['spotify-saved-shows'])?.isInvalidated).toBe(false);
    });
  });

  describe('playlist menu', () => {
    const own = (patch: Partial<Context> = {}) =>
      album({
        uri: playUri,
        type: 'playlist',
        name: 'Test Playlist',
        ownerId: 'listener',
        description: 'About',
        public: true,
        ...patch,
      });
    const menu = (w: VueWrapper) => w.find('[data-testid="spotify-playlist-menu"]');
    const inBody = (testid: string) =>
      document.body.querySelector<HTMLElement>(`[data-testid="${testid}"]`);
    const open = () => target({ type: 'playlist', uri: playUri, name: 'Test Playlist' });

    afterEach(() => {
      document.body.innerHTML = '';
    });

    it('is on a playlist the account owns only', async () => {
      const mine = await setup(idle(), own(), { target: open() });
      expect(menu(mine.wrapper).exists()).toBe(true);
      const theirs = await setup(idle(), own({ ownerId: 'someone' }), { target: open() });
      expect(menu(theirs.wrapper).exists()).toBe(false);
      const liked = await setup(idle(), album({ type: 'collection', name: 'Liked Songs' }), {
        target: target({ type: 'collection', uri: 'spotify:user:test:collection' }),
      });
      expect(menu(liked.wrapper).exists()).toBe(false);
      const anAlbum = await setup(idle(), album(), { target: target() });
      expect(menu(anAlbum.wrapper).exists()).toBe(false);
    });

    it('edits the details from the menu, prefilled from the context', async () => {
      const { wrapper, calls } = await setup(idle(), own(), { target: open() });
      await menu(wrapper).trigger('click');
      await wrapper.get('[data-testid="spotify-playlist-edit"]').trigger('click');
      await flushPromises();
      expect(inBody('spotify-playlist-name')).toMatchObject({ value: 'Test Playlist' });
      expect(inBody('spotify-playlist-description')).toMatchObject({ value: 'About' });
      expect(document.body.querySelector('[data-testid="spotify-playlist-public"]')).toBeNull();
      const name = inBody('spotify-playlist-name') as HTMLInputElement;
      name.value = 'Renamed';
      name.dispatchEvent(new Event('input'));
      await flushPromises();
      inBody('spotify-playlist-save')!.click();
      await flushPromises();
      expect(calls('PUT')).toEqual([
        ['/desktop/spotify/playlists/0000000000000000000009', { name: 'Renamed' }],
      ]);
      expect(inBody('spotify-playlist-name')).toBeNull();
    });

    it('asks before deleting, then removes it from the library and goes back', async () => {
      useSpotifyBrowse().open(open()); // also shows the search's page, as opening from the home does
      const { wrapper, calls } = await setup(idle(), own(), { target: open() });
      await menu(wrapper).trigger('click');
      await wrapper.get('[data-testid="spotify-playlist-delete"]').trigger('click');
      await flushPromises();
      expect(document.body.textContent).toContain('Remove “Test Playlist” from your library?');
      expect(calls('DELETE')).toEqual([]);
      inBody('spotify-playlist-delete-confirm')!.click();
      await flushPromises();
      expect(calls('DELETE')).toEqual([['/desktop/spotify/library', { uris: [playUri] }]]);
      expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Playlist deleted']);
      expect(useSpotifyBrowse().current.value).toBeUndefined();
      expect(useSpotifySearch().open.value).toBe(false);
    });

    it('drops the deleted playlist from the cache, and the recent row', async () => {
      const { wrapper, queryClient } = await setup(idle(), own(), { target: open() });
      queryClient.setQueryData(['spotify-recent'], {});
      const legacy = ['spotify-context', 'spotify:user:someone:playlist:0000000000000000000009'];
      queryClient.setQueryData(legacy, {});
      queryClient.setQueryData(['spotify-context', 'spotify:playlist:0000000000000000000008'], {});
      await menu(wrapper).trigger('click');
      await wrapper.get('[data-testid="spotify-playlist-delete"]').trigger('click');
      await flushPromises();
      inBody('spotify-playlist-delete-confirm')!.click();
      await flushPromises();
      expect(queryClient.getQueryData(['spotify-context', playUri])).toBeUndefined();
      expect(queryClient.getQueryState(['spotify-context', playUri])).toBeUndefined();
      expect(queryClient.getQueryState(legacy)).toBeUndefined();
      expect(queryClient.getQueryState(['spotify-recent'])?.isInvalidated).toBe(true);
      expect(
        queryClient.getQueryState(['spotify-context', 'spotify:playlist:0000000000000000000008']),
      ).toBeDefined();
    });

    it('keeps the confirmation open, and stays on the page, when the delete fails', async () => {
      useSpotifyBrowse().open(open());
      const { wrapper, fetchMock } = await setup(idle(), own(), { target: open() });
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        init?.method === 'DELETE'
          ? Promise.resolve(new Response('Spotify is down', { status: 502 }))
          : real(url, init),
      );
      await menu(wrapper).trigger('click');
      await wrapper.get('[data-testid="spotify-playlist-delete"]').trigger('click');
      await flushPromises();
      inBody('spotify-playlist-delete-confirm')!.click();
      await flushPromises();
      expect(inBody('spotify-playlist-delete-confirm')).not.toBeNull();
      expect(useSpotifyBrowse().current.value).toBeDefined();
      expect(useToastsStore().toasts).toMatchObject([
        { message: 'Spotify is down', kind: 'error' },
      ]);
    });
  });

  describe('playlist rows', () => {
    const items = '/desktop/spotify/playlists/0000000000000000000009/items';
    const own = (patch: Partial<Context> = {}) =>
      album({
        uri: playUri,
        type: 'playlist',
        name: 'Test Playlist',
        ownerId: 'listener',
        snapshotId: 'snap-1',
        complete: true,
        ...patch,
      });
    const open = () => target({ type: 'playlist', uri: playUri, name: 'Test Playlist' });
    const handle = (r: DOMWrapper<Element>) => r.find('[data-testid="spotify-detail-row-handle"]');
    const names = (rows: DOMWrapper<Element>[]) =>
      rows.map((r) => r.get('[data-testid="spotify-detail-row-play"]').text());
    const contextFetches = (fetchMock: Awaited<ReturnType<typeof setup>>['fetchMock']) =>
      fetchMock.mock.calls.filter(([u]) => String(u).startsWith('/desktop/spotify/context')).length;
    async function openMenu(r: DOMWrapper<Element>) {
      await r.get('[data-testid="spotify-row-menu"]').trigger('click');
      await flushPromises();
    }
    /** Answers the method's calls with status and text instead. */
    function refuse(
      fetchMock: Awaited<ReturnType<typeof setup>>['fetchMock'],
      method: string,
      status: number,
      text: string,
    ) {
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        init?.method === method ? Promise.resolve(new Response(text, { status })) : real(url, init),
      );
    }

    it('offers remove and move only on an owned playlist listed whole', async () => {
      const cases: [Context, boolean][] = [
        [own(), true],
        [own({ complete: false }), false],
        [own({ ownerId: 'someone' }), false],
        [own({ ownerId: 'someone', collaborative: true }), false],
      ];
      for (const [ctx, shown] of cases) {
        wrapper?.unmount();
        const { rows } = await setup(idle(), ctx, { target: open() });
        expect(handle(rows()[0]!).exists()).toBe(shown);
        await openMenu(rows()[0]!);
        expect(rows()[0]!.find('[data-testid="spotify-row-menu-remove"]').exists()).toBe(shown);
        expect(rows()[0]!.find('[data-testid="spotify-row-menu-up"]').exists()).toBe(shown);
      }
    });

    /** Holds the next fetches of the context until the returned function answers them with next. */
    function holdContext(fetchMock: Awaited<ReturnType<typeof setup>>['fetchMock'], next: Context) {
      const real = fetchMock.getMockImplementation()!;
      const held: (() => void)[] = [];
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        url.startsWith('/desktop/spotify/context')
          ? new Promise((resolve) => {
              held.push(() => resolve(new Response(JSON.stringify(next))));
            })
          : real(url, init),
      );
      return () => held.splice(0).forEach((answer) => answer());
    }
    const messages = () => useToastsStore().toasts.map((t) => t.message);

    it('removes a track by its URI at the playlist version, toasting once refetched', async () => {
      const relinked = { ...track(9), linkedFrom: track(2).uri };
      const { rows, calls, fetchMock } = await setup(
        idle(),
        own({ tracks: [track(1), relinked, track(3)] }),
        { target: open() },
      );
      const answer = holdContext(fetchMock, own({ tracks: [track(1), track(3)], total: 2 }));
      await openMenu(rows()[1]!);
      await rows()[1]!.get('[data-testid="spotify-row-menu-remove"]').trigger('click');
      await flushPromises();
      expect(calls('DELETE')).toEqual([[items, { uris: [track(2).uri], snapshotId: 'snap-1' }]]);
      expect(messages()).toEqual([]);
      answer();
      await flushPromises();
      expect(names(rows())).toEqual(['Sine 1', 'Sine 3']);
      expect(messages()).toEqual(['Removed from Test Playlist']);
    });

    it.each([
      [
        [track(1), track(1), track(2)],
        [track(1), track(2)],
        'Removed 1 of 2 copies from Test Playlist',
      ],
      [
        [track(1), track(2)],
        [track(1), track(2)],
        'Spotify took the removal, but Test Playlist still lists the track',
      ],
    ])('says what the refetched list holds after a remove', async (listed, after, message) => {
      const { rows, fetchMock } = await setup(
        idle(),
        own({ tracks: listed, total: listed.length }),
        {
          target: open(),
        },
      );
      const answer = holdContext(fetchMock, own({ tracks: after, total: after.length }));
      await openMenu(rows()[0]!);
      await rows()[0]!.get('[data-testid="spotify-row-menu-remove"]').trigger('click');
      await flushPromises();
      answer();
      await flushPromises();
      expect(messages()).toEqual([message]);
    });

    it('edits a playlist opened by its legacy URI by its id, at its version', async () => {
      const { rows, calls } = await setup(idle(), own(), {
        target: target({
          type: 'playlist',
          uri: 'spotify:user:listener:playlist:0000000000000000000009',
          name: 'Test Playlist',
        }),
      });
      await openMenu(rows()[0]!);
      await rows()[0]!.get('[data-testid="spotify-row-menu-remove"]').trigger('click');
      await flushPromises();
      expect(calls('DELETE')).toEqual([[items, { uris: [track(1).uri], snapshotId: 'snap-1' }]]);
    });

    it('sends the version Spotify answered when the refetch after an edit fails', async () => {
      const { rows, calls, fetchMock } = await setup(idle(), own(), { target: open() });
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        url.startsWith('/desktop/spotify/context')
          ? Promise.resolve(new Response('Spotify is down', { status: 502 }))
          : real(url, init),
      );
      await handle(rows()[0]!).trigger('dragstart');
      await rows()[1]!.trigger('drop');
      await flushPromises();
      await handle(rows()[0]!).trigger('dragstart');
      await rows()[2]!.trigger('drop');
      await flushPromises();
      expect(calls('PUT').map(([, body]) => body.snapshotId)).toEqual(['snap-1', 'snap-2']);
    });

    it.each([
      ['the row that takes its place', 1, [track(1), track(3)], 'Sine 3'],
      ['the previous row when the last goes', 2, [track(1), track(2)], 'Sine 2'],
    ])('focuses %s after a remove', async (_, at, left, focused) => {
      const { rows, fetchMock } = await setup(idle(), own(), { target: open() }, true);
      const answer = holdContext(fetchMock, own({ tracks: left, total: left.length }));
      await openMenu(rows()[at]!);
      await rows()[at]!.get('[data-testid="spotify-row-menu-remove"]').trigger('click');
      await flushPromises();
      answer();
      await flushPromises();
      const row = rows().find((r) => r.element.contains(document.activeElement));
      expect(row?.get('[data-testid="spotify-detail-row-play"]').text()).toBe(focused);
      expect(document.activeElement?.getAttribute('data-testid')).toBe('spotify-row-menu');
    });

    it('goes by the answer to a remove when the list does not come back', async () => {
      const { rows, fetchMock } = await setup(idle(), own(), { target: open() });
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        url.startsWith('/desktop/spotify/context')
          ? Promise.resolve(new Response('Spotify is down', { status: 502 }))
          : real(url, init),
      );
      await openMenu(rows()[0]!);
      await rows()[0]!.get('[data-testid="spotify-row-menu-remove"]').trigger('click');
      await flushPromises();
      expect(messages()).toEqual(['Removed from Test Playlist']);
    });

    it('keeps the edits disabled after a refused one until the list is back', async () => {
      const { rows, fetchMock } = await setup(idle(), own(), { target: open() });
      refuse(fetchMock, 'PUT', 409, 'The playlist changed, reload');
      const answer = holdContext(fetchMock, own({ snapshotId: 'snap-3' }));
      await handle(rows()[0]!).trigger('dragstart');
      await rows()[1]!.trigger('drop');
      await flushPromises();
      expect(handle(rows()[0]!).attributes('draggable')).toBe('false');
      answer();
      await flushPromises();
      expect(handle(rows()[0]!).attributes('draggable')).toBe('true');
    });

    it('disables the edits while one waits for Spotify', async () => {
      const { rows, calls, fetchMock } = await setup(idle(), own(), { target: open() });
      holdContext(fetchMock, own());
      await handle(rows()[0]!).trigger('dragstart');
      await rows()[1]!.trigger('drop');
      await flushPromises();
      expect(handle(rows()[0]!).attributes('draggable')).toBe('false');
      await openMenu(rows()[2]!);
      for (const id of ['remove', 'up', 'down']) {
        expect(
          rows()[2]!.get(`[data-testid="spotify-row-menu-${id}"]`).attributes('disabled'),
        ).toBeDefined();
      }
      await handle(rows()[2]!).trigger('dragstart');
      await rows()[1]!.trigger('drop');
      await flushPromises();
      expect(calls('PUT')).toHaveLength(1);
    });

    it('moves a dropped row at once and sends its move', async () => {
      const { rows, calls, fetchMock } = await setup(idle(), own(), { target: open() });
      const real = fetchMock.getMockImplementation()!;
      let answer = () => {};
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        init?.method === 'PUT'
          ? new Promise((resolve) => {
              answer = () => resolve(new Response(JSON.stringify({ snapshotId: 'snap-2' })));
            })
          : real(url, init),
      );
      await handle(rows()[0]!).trigger('dragstart');
      await rows()[2]!.trigger('dragover');
      expect(rows()[2]!.find('[data-testid="spotify-detail-drop-line"]').exists()).toBe(true);
      expect(rows()[0]!.find('[data-testid="spotify-detail-drop-line"]').exists()).toBe(false);
      await rows()[2]!.trigger('drop');
      await flushPromises();
      expect(names(rows())).toEqual(['Sine 2', 'Sine 3', 'Sine 1']);
      expect(calls('PUT')).toEqual([
        [items, { rangeStart: 0, insertBefore: 3, snapshotId: 'snap-1' }],
      ]);
      answer();
      await flushPromises();
      expect(useToastsStore().toasts).toEqual([]);
    });

    it('moves a row up from below as Spotify counts it', async () => {
      const { rows, calls } = await setup(idle(), own(), { target: open() });
      await handle(rows()[2]!).trigger('dragstart');
      await rows()[0]!.trigger('dragover');
      await rows()[0]!.trigger('drop');
      await flushPromises();
      expect(calls('PUT')).toEqual([
        [items, { rangeStart: 2, insertBefore: 0, snapshotId: 'snap-1' }],
      ]);
    });

    it('puts a refused move back and toasts the error', async () => {
      const { rows, fetchMock } = await setup(idle(), own(), { target: open() });
      refuse(fetchMock, 'PUT', 502, 'Spotify is down');
      // The playlist is not fetched again in time, so the list shows what the move put back.
      const real = fetchMock.getMockImplementation()!;
      fetchMock.mockImplementation((url: string, init?: RequestInit) =>
        url.startsWith('/desktop/spotify/context') ? new Promise(() => {}) : real(url, init),
      );
      await handle(rows()[0]!).trigger('dragstart');
      await rows()[1]!.trigger('drop');
      await flushPromises();
      expect(names(rows())).toEqual(['Sine 1', 'Sine 2', 'Sine 3']);
      expect(useToastsStore().toasts).toMatchObject([
        { message: 'Spotify is down', kind: 'error' },
      ]);
    });

    it('toasts a stale version and fetches the playlist again', async () => {
      const { rows, fetchMock } = await setup(idle(), own(), { target: open() });
      refuse(fetchMock, 'DELETE', 409, 'The playlist changed, reload');
      const fetched = contextFetches(fetchMock);
      await openMenu(rows()[0]!);
      await rows()[0]!.get('[data-testid="spotify-row-menu-remove"]').trigger('click');
      await flushPromises();
      expect(useToastsStore().toasts).toMatchObject([
        { message: 'The playlist changed, reload', kind: 'error' },
      ]);
      expect(contextFetches(fetchMock)).toBe(fetched + 1);
    });

    it('moves a row from its menu, with no Move up on the first or Move down on the last', async () => {
      const { rows, calls } = await setup(idle(), own(), { target: open() });
      await openMenu(rows()[0]!);
      expect(
        rows()[0]!.get('[data-testid="spotify-row-menu-up"]').attributes('disabled'),
      ).toBeDefined();
      expect(
        rows()[0]!.get('[data-testid="spotify-row-menu-down"]').attributes('disabled'),
      ).toBeUndefined();
      await rows()[0]!.get('[data-testid="spotify-row-menu-down"]').trigger('click');
      await flushPromises();
      expect(calls('PUT')).toEqual([
        [items, { rangeStart: 0, insertBefore: 2, snapshotId: 'snap-1' }],
      ]);
      await openMenu(rows()[2]!);
      expect(
        rows()[2]!.get('[data-testid="spotify-row-menu-down"]').attributes('disabled'),
      ).toBeDefined();
    });

    it('still plays a clicked row, and dragging or clicking the handle plays nothing', async () => {
      const { rows, posts } = await setup(idle(), own(), { target: open() });
      await handle(rows()[0]!).trigger('dragstart');
      await handle(rows()[0]!).trigger('click');
      await rows()[0]!.trigger('drop');
      await flushPromises();
      expect(posts()).toEqual([]);
      await rows()[1]!.trigger('click');
      await flushPromises();
      expect(posts()).toEqual([
        [
          '/desktop/spotify/player/play',
          { contextUri: playUri, offsetUri: track(2).uri, deviceId: 'dev-mac' },
        ],
      ]);
    });
  });

  describe('the library copy', () => {
    const local = (w: VueWrapper) => w.find('[data-testid="spotify-detail-local"]');

    it('links an album the library holds and plays it from there', async () => {
      localMatch = (it) =>
        it.artist === 'Test Artist' && it.album === 'Test Album'
          ? { artistId: 3, albumId: 5, exact: true }
          : {};
      const { wrapper, posts } = await setup(idle(), album(), {
        target: target({ artists: ['Test Artist'] }),
      });
      expect(local(wrapper).text()).toBe('In your library');
      expect(local(wrapper).attributes('href')).toBe('/album/5');
      await wrapper.find('[data-testid="spotify-detail-play-local"]').trigger('click');
      await flushPromises();
      expect(posts().some(([, body]) => body.albumId === 5)).toBe(true);
    });

    it('says an album found only as another edition is possibly held', async () => {
      localMatch = () => ({ artistId: 3, albumId: 5 });
      const { wrapper } = await setup(idle(), album(), {
        target: target({ artists: ['Test Artist'] }),
      });
      expect(local(wrapper).text()).toBe('Possibly in your library');
    });

    it('links an artist the library holds', async () => {
      localMatch = (it) => (it.artist === 'Test Artist' && !it.album ? { artistId: 3 } : {});
      const { wrapper } = await setup(idle(), artistContext(), {
        target: target({ type: 'artist', uri: artistUri, name: 'Test Artist' }),
      });
      expect(local(wrapper).attributes('href')).toBe('/artist/3');
    });

    it('shows nothing for an album the library lacks, or one whose artist is unknown', async () => {
      localMatch = () => ({ artistId: 3 });
      const { wrapper } = await setup(idle(), album(), {
        target: target({ artists: ['Test Artist'] }),
      });
      expect(local(wrapper).exists()).toBe(false);
      expect(wrapper.find('[data-testid="spotify-detail-play-local"]').exists()).toBe(false);
      wrapper.unmount();
      const second = await setup(idle(), album(), { target: target() });
      expect(local(second.wrapper).exists()).toBe(false);
    });
  });
});
