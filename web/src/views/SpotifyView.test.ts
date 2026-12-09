import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { type Component, defineComponent, h } from 'vue';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter, RouterView } from 'vue-router';
import type { SoloistStatus, SpotifyAccountState, SpotifyDevice, SpotifyState } from '@/api/types';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { useSpotifyStore } from '@/stores/spotify';
import { useAuthStore } from '@/stores/auth';
import NowPlayingBar from '@/components/layout/NowPlayingBar.vue';
import SpotifyDevices from '@/components/spotify/SpotifyDevices.vue';
import SpotifyView from './SpotifyView.vue';

const disconnected = {
  configured: false,
  connected: false,
  user: '',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

function soloist(patch: Partial<SoloistStatus> = {}): SoloistStatus {
  return {
    mode: 'launch',
    state: 'ready',
    deviceName: 'Test Mac',
    remote: false,
    snapshot: null,
    ...patch,
  };
}

function state(patch: Partial<SpotifyState> = {}): SpotifyState {
  return { soloist: soloist(), account: disconnected, player: null, devices: [], ...patch };
}

function device(patch: Partial<SpotifyDevice>): SpotifyDevice {
  return {
    id: 'dev',
    name: 'Speaker',
    type: 'Speaker',
    active: false,
    volume: 50,
    restricted: false,
    soloist: false,
    ...patch,
  };
}

function respond(status: number, body?: unknown) {
  return Promise.resolve(
    new Response(body === undefined ? null : JSON.stringify(body), { status }),
  );
}

let wrapper: VueWrapper | undefined;
/** What GET /desktop/spotify/context answers, or undefined for a 404. */
let contextBody: unknown;
/** What GET /desktop/spotify/search answers, or undefined for a 404. */
let searchBody: unknown;
/** What other GET routes answer, by URL; a URL not here is a 404. */
let bodies: Record<string, unknown> = {};

async function setup(
  current: SpotifyState,
  settings: object = {},
  component: Component = SpotifyDevices,
  at = '/devices',
) {
  localStorage.clear();
  const meta = document.createElement('meta');
  meta.name = 'musicd-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    if (init?.method === 'POST') return respond(204);
    if (url === '/desktop/spotify/state') return respond(200, current);
    if (url === '/desktop/spotify/settings') return respond(200, settings);
    if (url.startsWith('/desktop/spotify/context?') && contextBody) {
      return respond(200, contextBody);
    }
    if (url.startsWith('/desktop/spotify/search?') && searchBody) {
      return respond(200, searchBody);
    }
    if (url in bodies) return respond(200, bodies[url]);
    return respond(404, {});
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['home', 'settings', 'spotify', 'devices', 'queue', 'now-playing'].map((name) => ({
      path: name === 'spotify' ? '/spotify/:section?' : `/${name}`,
      name,
      component: name === 'spotify' ? SpotifyView : { template: '<p />' },
    })),
  });
  await router.push(at);
  wrapper = mount(component, {
    global: { plugins: [pinia, router, [VueQueryPlugin, { queryClient: new QueryClient() }]] },
  });
  await flushPromises();
  return { wrapper, fetchMock, router };
}

/** The router view as App.vue renders it: a new view for every URL. */
const Routed = defineComponent(
  () => () =>
    h(RouterView, null, {
      default: ({ Component: c, route }: { Component?: Component; route: { fullPath: string } }) =>
        c ? h(c, { key: route.fullPath }) : null,
    }),
);

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  useSpotifySearch().reset();
  useSpotifyBrowse().reset();
  contextBody = undefined;
  searchBody = undefined;
  bodies = {};
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="musicd-desktop-player"]').forEach((m) => m.remove());
});

describe('Devices page: Soloist', () => {
  it.each([
    [soloist({ state: 'not_paired' }), "Pick 'Test Mac' in the Spotify app"],
    [soloist({ state: 'expired' }), 'Download a new Soloist build'],
    [soloist({ state: 'ready' }), "'Test Mac' is ready. Pick it in the Spotify app to play on it."],
    [soloist({ state: 'not_installed' }), "Soloist isn't installed"],
    [soloist({ state: 'unsupported' }), 'Soloist has no build for this Mac'],
    [soloist({ state: 'starting', mode: 'connect' }), 'Connecting to Soloist'],
    [soloist({ state: 'error', message: 'no Soloist address set' }), 'no Soloist address set'],
  ])('says what to do next (%#)', async (st, text) => {
    const { wrapper } = await setup(state({ soloist: st }));
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toContain(text);
  });

  it('sends an expired Soloist to both a new build and the settings that restart it', async () => {
    const { wrapper } = await setup(state({ soloist: soloist({ state: 'expired' }) }));
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toContain(
      'save the Spotify settings',
    );
    const links = wrapper
      .get('[aria-labelledby="soloist-heading"]')
      .findAll('a')
      .map((a) => a.text());
    expect(links).toContain('Get Soloist');
    expect(links).toContain('Spotify settings');
  });

  it('names the address an unreachable Soloist is set to', async () => {
    const { wrapper } = await setup(
      state({ soloist: soloist({ mode: 'connect', state: 'unreachable', remote: true }) }),
      { soloist: { addr: '192.168.1.10:9000' }, account: { clientId: '' } },
    );
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toBe(
      "Soloist isn't answering at 192.168.1.10:9000.",
    );
    expect(wrapper.text()).toContain('anyone on its network can control it');
  });
});

describe('Devices page: Soloist row', () => {
  const connected = { ...disconnected, configured: true, connected: true };
  const row = device({ id: 'dev-mac', name: 'Test Mac', soloist: true });

  it('shows the Soloist state on its row, with no separate notice', async () => {
    const { wrapper } = await setup(
      state({ account: connected, devices: [row], soloist: soloist({ state: 'ready' }) }),
    );
    expect(wrapper.get('[data-device="dev-mac"]').text()).toContain('Ready');
    expect(wrapper.find('[data-testid="soloist-message"]').exists()).toBe(false);
  });

  it('marks the row it plays on, with no notice', async () => {
    const { wrapper } = await setup(
      state({
        account: connected,
        devices: [{ ...row, active: true }],
        soloist: soloist({ state: 'playing' }),
      }),
    );
    expect(wrapper.get('[data-device="dev-mac"]').text()).toContain('Soloist');
    expect(wrapper.find('[data-testid="soloist-message"]').exists()).toBe(false);
  });

  it.each([
    [soloist({ state: 'expired' }), 'Download a new Soloist build'],
    [soloist({ state: 'unreachable', mode: 'connect' }), "Soloist isn't answering"],
    [soloist({ state: 'off' }), 'Soloist is off'],
  ])('still shows the notice when it needs doing, row or not (%#)', async (st, text) => {
    const { wrapper } = await setup(state({ account: connected, devices: [row], soloist: st }), {
      soloist: { addr: '192.168.1.10:9000' },
      account: { clientId: '' },
    });
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toContain(text);
    expect(wrapper.text()).toContain('Spotify settings');
  });

  it('offers Get Soloist for an expired build', async () => {
    const { wrapper } = await setup(
      state({ account: connected, devices: [row], soloist: soloist({ state: 'expired' }) }),
    );
    expect(wrapper.text()).toContain('Get Soloist');
  });

  it('keeps the pick-it notice for an unpaired Soloist even when a row shows', async () => {
    const { wrapper } = await setup(
      state({ account: connected, devices: [row], soloist: soloist({ state: 'not_paired' }) }),
    );
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toContain(
      "Pick 'Test Mac' in the Spotify app",
    );
  });

  it('tells where to pick it when the account lists no Soloist row', async () => {
    const { wrapper } = await setup(
      state({
        account: connected,
        devices: [device({ id: 'dev-tv', name: 'TV' })],
        soloist: soloist({ state: 'not_paired' }),
      }),
    );
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toContain(
      "Pick 'Test Mac' in the Spotify app",
    );
  });

  it('tells where to pick it without an account', async () => {
    const { wrapper } = await setup(state({ soloist: soloist({ state: 'not_paired' }) }));
    expect(wrapper.get('[data-testid="soloist-message"]').text()).toContain(
      "Pick 'Test Mac' in the Spotify app",
    );
  });

  it('keeps the remote warning when the row carries the state', async () => {
    const { wrapper } = await setup(
      state({
        account: connected,
        devices: [row],
        soloist: soloist({ state: 'ready', mode: 'connect', remote: true }),
      }),
    );
    expect(wrapper.find('[data-testid="soloist-message"]').exists()).toBe(false);
    expect(wrapper.text()).toContain('anyone on its network can control it');
  });
});

describe('SpotifyView playback', () => {
  // What plays shows once the player bar has opened it.
  beforeEach(() => useSpotifyBrowse().openPlaying());
  it("shows the Soloist's track without an account, linked to open.spotify.com", async () => {
    const { wrapper, fetchMock } = await setup(
      state({
        soloist: soloist({
          state: 'playing',
          snapshot: {
            loggedIn: true,
            active: true,
            deviceName: 'Test Mac',
            playing: true,
            track: {
              uri: 'spotify:track:0000000000000000000002',
              name: 'Square',
              artists: ['Test Artist'],
              album: 'Test Album',
              coverUrl: '',
              durationMs: 100_000,
            },
            positionMs: 5_000,
            volume: 70,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
          },
        }),
      }),
      {},
      SpotifyView,
    );
    const url = 'https://open.spotify.com/track/0000000000000000000002';
    const title = wrapper.findAll('a').find((a) => a.text() === 'Square')!;
    expect(title.attributes('href')).toBe(url);
    expect(wrapper.get('[data-testid="spotify-cover"]').attributes('href')).toBe(url);
    expect(wrapper.text()).toContain('Test Artist · Test Album');
    expect(wrapper.text()).toContain('Connect your Spotify account');

    expect(wrapper.find('button[aria-label="Pause"]').exists()).toBe(false);
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
  });

  it('has no transport, seek or volume of its own', async () => {
    const { wrapper } = await setup(
      state({
        account: { ...disconnected, configured: true, connected: true },
        devices: [device({ id: 'dev-mac', name: 'Test Mac', soloist: true, active: true })],
        soloist: soloist({
          state: 'playing',
          snapshot: {
            loggedIn: true,
            active: true,
            deviceName: 'Test Mac',
            playing: false,
            track: {
              uri: 'spotify:track:0000000000000000000002',
              name: 'Square',
              artists: ['Test Artist'],
              album: 'Test Album',
              coverUrl: '',
              durationMs: 100_000,
            },
            positionMs: 5_000,
            volume: 70,
            shuffle: false,
            repeatContext: false,
            repeatTrack: false,
          },
        }),
      }),
      {},
      SpotifyView,
    );
    expect(wrapper.text()).toContain('Paused');
    for (const label of ['Play', 'Pause', 'Next track', 'Previous track', 'Shuffle']) {
      expect(wrapper.find(`button[aria-label="${label}"]`).exists()).toBe(false);
    }
    expect(wrapper.find('[role="slider"]').exists()).toBe(false);
  });

  it('moves playback with Use, never to a restricted device', async () => {
    const { wrapper, fetchMock } = await setup(
      state({
        account: { ...disconnected, configured: true, connected: true },
        player: {
          device: { id: 'dev-wiim', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
          playing: false,
          track: {
            uri: 'spotify:track:0000000000000000000001',
            name: 'Track',
            artists: ['Artist'],
            album: 'Album',
            coverUrl: '',
            durationMs: 1000,
            url: '',
          },
          positionMs: 0,
          shuffle: false,
          repeat: 'off',
        },
        devices: [
          device({ id: 'dev-wiim', name: 'WiiM', active: true }),
          device({ id: 'dev-mac', name: 'Test Mac', soloist: true }),
          device({ id: 'dev-tv', name: 'TV', restricted: true }),
        ],
      }),
    );
    const items = wrapper.findAll('li');
    // The paused playback's device only takes the bar.
    expect(items[0]!.get('button').attributes('aria-label')).toBe(
      'Show Spotify on WiiM in the player bar',
    );
    expect(items[1]!.text()).toContain('Soloist');
    expect(items[2]!.get('button').attributes()).toHaveProperty('disabled');

    await wrapper.get('button[aria-label="Move Spotify to Test Mac"]').trigger('click');
    await flushPromises();
    const post = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST')!;
    expect(post[0]).toBe('/desktop/spotify/transfer');
    expect(JSON.parse(post[1]!.body as string)).toEqual({ deviceId: 'dev-mac', play: false });
  });

  it('with no playback, marks where a play starts and changes it with Use', async () => {
    const { wrapper, fetchMock } = await setup(
      state({
        account: { ...disconnected, configured: true, connected: true },
        devices: [
          device({ id: 'dev-wiim', name: 'WiiM' }),
          device({ id: 'dev-mac', name: 'Test Mac', soloist: true }),
          device({ id: 'dev-tv', name: 'TV', restricted: true }),
        ],
      }),
    );
    const row = (id: string) => wrapper.get(`[data-device="${id}"]`);
    // The Soloist is where a play starts until another device is picked.
    expect(row('dev-mac').text()).toContain('Starts here');
    expect(row('dev-mac').find('button').exists()).toBe(false);
    expect(row('dev-tv').get('button').attributes()).toHaveProperty('disabled');

    await wrapper.get('button[aria-label="Start Spotify on WiiM"]').trigger('click');
    await flushPromises();
    expect(row('dev-wiim').text()).toContain('Starts here');
    expect(row('dev-mac').text()).not.toContain('Starts here');
    expect(fetchMock.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
  });
});

describe('SpotifyView context', () => {
  // What plays shows once the player bar has opened it.
  beforeEach(() => useSpotifyBrowse().openPlaying());
  const connected = { ...disconnected, configured: true, connected: true };
  const track = (n: number) => ({
    uri: `spotify:track:000000000000000000000${n}`,
    name: `Sine ${n}`,
    artists: ['Test Artist'],
    album: 'Test Album',
    coverUrl: '',
    durationMs: 180_000,
    url: '',
  });
  const playing = (context: { uri: string; type: string } | null) =>
    state({
      account: connected,
      player: {
        device: { id: 'dev-1', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
        playing: true,
        track: track(2),
        context,
        positionMs: 0,
        shuffle: false,
        repeat: 'off',
      },
    });

  it('shows the album that plays, with its tracks, and plays a clicked one in it', async () => {
    const uri = 'spotify:album:0000000000000000000001';
    contextBody = {
      uri,
      type: 'album',
      name: 'Test Album',
      owner: 'Test Artist',
      coverUrl: '',
      url: 'https://open.spotify.com/album/0000000000000000000001',
      total: 2,
      tracks: [track(1), track(2)],
      unavailable: '',
    };
    const { wrapper, fetchMock } = await setup(playing({ uri, type: 'album' }), {}, SpotifyView);
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(true);
    const rows = wrapper.findAll('[data-testid="spotify-detail-row"]');
    expect(rows).toHaveLength(2);
    expect(rows[1]!.attributes('aria-current')).toBe('true');
    expect(wrapper.text()).toContain('Move it to another speaker in');

    await rows[0]!.trigger('click');
    await flushPromises();
    const post = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST')!;
    expect(post[0]).toBe('/desktop/spotify/player/play');
    expect(JSON.parse(post[1]!.body as string)).toEqual({
      contextUri: uri,
      offsetUri: track(1).uri,
    });
  });

  it.each([
    ['a playlist', 'spotify:playlist:0000000000000000000005', 'playlist'],
    ['Liked Songs', 'spotify:user:listener:collection', 'collection'],
    ['an artist', 'spotify:artist:0000000000000000000007', 'artist'],
  ])('shows the page of %s', async (_, uri, type) => {
    contextBody = {
      uri,
      type,
      name: 'Test Context',
      owner: '',
      coverUrl: '',
      url: '',
      total: 0,
      tracks: null,
      unavailable: 'restricted',
    };
    const { wrapper } = await setup(playing({ uri, type }), {}, SpotifyView);
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(true);
    expect(wrapper.get('h2').text()).toBe('Test Context');
  });

  it.each([
    ['no context', null],
    ['a show', { uri: 'spotify:show:0000000000000000000001', type: 'show' }],
  ])('shows the playing track alone with %s', async (_, context) => {
    const { wrapper } = await setup(playing(context), {}, SpotifyView);
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(false);
    expect(wrapper.text()).toContain('Test Artist · Test Album');
  });
});

describe('SpotifyView with nothing playing', () => {
  it('shows "Nothing playing" for the Soloist without an account', async () => {
    const { wrapper } = await setup(state(), {}, SpotifyView);
    expect(wrapper.text()).toContain('Nothing playing');
  });
});

describe('SpotifyView home', () => {
  const connected = { ...disconnected, configured: true, connected: true };
  const track = {
    uri: 'spotify:track:0000000000000000000001',
    name: 'Sine 1',
    artists: ['Test Artist'],
    album: 'Test Album',
    coverUrl: '',
    durationMs: 180_000,
    url: '',
  };
  const home = '[data-testid="spotify-home"]';
  beforeEach(() => useSpotifyBrowse().reset());
  const playing = state({
    account: connected,
    player: {
      device: { id: 'dev-1', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
      playing: true,
      track,
      context: null,
      positionMs: 0,
      shuffle: false,
      repeat: 'off',
    },
  });

  it('shows the home when nothing plays and the box is empty', async () => {
    const { wrapper } = await setup(state({ account: connected }), {}, SpotifyView);
    expect(wrapper.find(home).exists()).toBe(true);
  });

  it('shows the home, not the last context, when a pause leaves no track', async () => {
    const uri = 'spotify:album:0000000000000000000001';
    const { wrapper } = await setup(
      state({
        account: connected,
        player: {
          device: { id: 'dev-1', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
          playing: false,
          track,
          context: { uri, type: 'album' },
          positionMs: 0,
          shuffle: false,
          repeat: 'off',
        },
      }),
      {},
      SpotifyView,
    );
    expect(wrapper.find(home).exists()).toBe(true);
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(false);
  });

  it('keeps the paused context once the player bar opened it', async () => {
    const uri = 'spotify:album:0000000000000000000001';
    contextBody = {
      uri,
      type: 'album',
      name: 'Test Album',
      owner: 'Test Artist',
      coverUrl: '',
      url: '',
      total: 1,
      tracks: [track],
      unavailable: '',
    };
    useSpotifyBrowse().openPlaying();
    const { wrapper } = await setup(
      state({
        account: connected,
        player: {
          device: { id: 'dev-1', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
          playing: false,
          track,
          context: { uri, type: 'album' },
          positionMs: 0,
          shuffle: false,
          repeat: 'off',
        },
      }),
      {},
      SpotifyView,
    );
    expect(wrapper.find(home).exists()).toBe(false);
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(true);
  });

  it('shows no home without an account', async () => {
    const { wrapper } = await setup(state(), {}, SpotifyView);
    expect(wrapper.find(home).exists()).toBe(false);
    expect(wrapper.text()).toContain('Nothing playing');
  });

  it('shows the home while something plays, until the player bar opens what plays', async () => {
    const { wrapper } = await setup(playing, {}, SpotifyView);
    expect(wrapper.find(home).exists()).toBe(true);
    expect(wrapper.find('[aria-label="Playing on Spotify"]').exists()).toBe(false);
    useSpotifyBrowse().openPlaying();
    await flushPromises();
    expect(wrapper.find(home).exists()).toBe(false);
    expect(wrapper.find('[aria-label="Playing on Spotify"]').exists()).toBe(true);
  });

  it('hides the home while the search shows, and brings it back when the search closes', async () => {
    const { wrapper } = await setup(state({ account: connected }), {}, SpotifyView);
    useSpotifySearch().show();
    await flushPromises();
    expect(wrapper.find(home).exists()).toBe(false);
    useSpotifySearch().close();
    await flushPromises();
    expect(wrapper.find(home).exists()).toBe(true);
  });
});

describe('SpotifyView search', () => {
  // What plays shows once the player bar has opened it.
  beforeEach(() => useSpotifyBrowse().openPlaying());
  it('offers a Spotify search with a connected account', async () => {
    const { wrapper } = await setup(
      state({ account: { ...disconnected, configured: true, connected: true } }),
      {},
      SpotifyView,
    );
    expect(wrapper.find('[data-testid="spotify-search"] input[type="search"]').exists()).toBe(true);
  });

  const connected = { ...disconnected, configured: true, connected: true };
  const uri = (n: number) => `spotify:track:${String(n).padStart(22, '0')}`;
  const albumUri = 'spotify:album:0000000000000000000001';
  const track = (n: number) => ({
    uri: uri(n),
    name: `Sine ${n}`,
    artists: ['Test Artist'],
    album: 'Test Album',
    albumUri,
    coverUrl: '',
    durationMs: 180_000,
    url: '',
  });
  const playing = (n: number, context: { uri: string; type: string } | null) =>
    state({
      account: connected,
      player: {
        device: { id: 'dev-1', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
        playing: true,
        track: track(n),
        context,
        positionMs: 0,
        shuffle: false,
        repeat: 'off',
      },
    });
  const playingSection = '[aria-label="Playing on Spotify"]';

  async function search(text: string) {
    await wrapper!.get('input[type="search"]').setValue(text);
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
  }

  function answer() {
    contextBody = {
      uri: albumUri,
      type: 'album',
      name: 'Test Album',
      owner: 'Test Artist',
      coverUrl: '',
      url: '',
      total: 2,
      tracks: [track(1), track(2)],
      unavailable: '',
    };
    const empty = { items: [], total: 0, hasMore: false, next: 0 };
    searchBody = {
      tracks: { items: [track(1), track(2)], total: 2, hasMore: false, next: 2 },
      albums: empty,
      artists: empty,
    };
  }

  it.each([
    ['the album that plays', { uri: albumUri, type: 'album' }],
    ['the track that plays alone', null],
  ])('shows the results in place of %s until the player bar closes them', async (_, context) => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    answer();
    const { wrapper } = await setup(playing(2, context), {}, SpotifyView);
    expect(wrapper.find(playingSection).exists()).toBe(true);

    await search('sine');
    expect(wrapper.findAll('[data-testid="spotify-search-track"]')).toHaveLength(2);
    expect(wrapper.find(playingSection).exists()).toBe(false);

    useSpotifySearch().close();
    await flushPromises();
    expect(wrapper.find(playingSection).exists()).toBe(true);
    expect(wrapper.find('[data-testid="spotify-search-track"]').exists()).toBe(false);
    const input = wrapper.get('input[type="search"]');
    expect((input.element as HTMLInputElement).value).toBe('sine');

    // Focusing the box brings the results back.
    await input.trigger('focus');
    expect(wrapper.findAll('[data-testid="spotify-search-track"]')).toHaveLength(2);
    expect(wrapper.find(playingSection).exists()).toBe(false);
  });

  it('marks a song played from the results there, with no second list under them', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    answer();
    const { wrapper, fetchMock } = await setup(playing(2, null), {}, SpotifyView);
    await search('sine');
    await wrapper.findAll('[data-testid="spotify-search-track"]')[0]!.trigger('click');
    await flushPromises();
    const post = fetchMock.mock.calls.find(([, init]) => init?.method === 'POST')!;
    expect(post[0]).toBe('/desktop/spotify/player/play');
    expect(JSON.parse(post[1]!.body as string)).toMatchObject({ trackUri: uri(1) });

    // Spotify reports the song, from its album.
    useSpotifyStore().state = playing(1, { uri: albumUri, type: 'album' });
    await flushPromises();
    const rows = wrapper.findAll('[data-testid="spotify-search-track"]');
    expect(rows.map((r) => r.attributes('aria-current'))).toEqual(['true', undefined]);
    expect(wrapper.find(playingSection).exists()).toBe(false);
    expect(wrapper.find('[data-testid="spotify-detail-row"]').exists()).toBe(false);
  });

  it('shows what plays again when the box is emptied', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    answer();
    const { wrapper } = await setup(playing(2, null), {}, SpotifyView);
    await search('sine');
    expect(wrapper.find(playingSection).exists()).toBe(false);
    await search('');
    expect(wrapper.find(playingSection).exists()).toBe(true);
  });

  it('shows what plays again when the box is emptied before the search starts', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    answer();
    const { wrapper } = await setup(playing(2, null), {}, SpotifyView);
    await wrapper.get('input[type="search"]').setValue('s');
    await wrapper.get('input[type="search"]').setValue('');
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
    expect(wrapper.find(playingSection).exists()).toBe(true);
  });

  it("keeps the player bar's close when the search starts after it", async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    answer();
    const { wrapper } = await setup(playing(2, null), {}, SpotifyView);
    await wrapper.get('input[type="search"]').setValue('sine');
    useSpotifySearch().close();
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();
    expect(wrapper.find(playingSection).exists()).toBe(true);
    expect(wrapper.find('[data-testid="spotify-search-track"]').exists()).toBe(false);
  });

  it('keeps showing what plays without an account when a name opens a page', async () => {
    const view = (await setup(state(), {}, SpotifyView)).wrapper;
    useSpotifyBrowse().openArtistByUri('spotify:artist:0000000000000000000009', 'Test Artist');
    await flushPromises();
    expect(view.find(playingSection).exists()).toBe(true);
  });

  it('finds an opened album again after the page was left and returned to', async () => {
    const connected = { ...disconnected, configured: true, connected: true };
    const { wrapper: first } = await setup(state({ account: connected }), {}, SpotifyView);
    useSpotifyBrowse().openArtistByUri('spotify:artist:0000000000000000000009', 'Test Artist');
    await flushPromises();
    first.unmount();
    wrapper = undefined;
    const { wrapper: second } = await setup(state({ account: connected }), {}, SpotifyView);
    expect(useSpotifyBrowse().current.value?.name).toBe('Test Artist');
    expect(second.find('[data-testid="spotify-home"]').exists()).toBe(false);
  });

  it('offers none without an account', async () => {
    const { wrapper } = await setup(state(), {}, SpotifyView);
    expect(wrapper.find('[data-testid="spotify-search"]').exists()).toBe(false);
  });
});

describe('SpotifyView sections', () => {
  const connected = { ...disconnected, configured: true, connected: true, id: 'listener' };
  const album = {
    uri: 'spotify:album:0000000000000000000001',
    name: 'Test Album',
    artists: ['Test Artist'],
    coverUrl: '',
    year: '2024',
    type: 'album' as const,
    url: '',
  };
  const page = <T>(items: T[]) => ({ items, total: items.length, hasMore: false, next: 0 });
  const tabs = 'nav[aria-label="Spotify sections"]';

  async function routed(at: string, account: SpotifyAccountState = connected) {
    return setup(state({ account }), {}, Routed, at);
  }

  it.each([
    ['/spotify/playlists', 'spotify-section-playlists'],
    ['/spotify/liked', 'spotify-section-liked'],
    ['/spotify/albums', 'spotify-section-albums'],
    ['/spotify/artists', 'spotify-section-artists'],
    ['/spotify/podcasts', 'spotify-section-podcasts'],
    ['/spotify', 'spotify-home'],
    ['/spotify/unknown', 'spotify-home'],
  ])('renders the page of %s', async (at, testid) => {
    const { wrapper } = await routed(at);
    expect(wrapper.find(`[data-testid="${testid}"]`).exists()).toBe(true);
    const pages = wrapper
      .findAll('[data-testid]')
      .filter((w) =>
        /^spotify-(home|section-(playlists|liked|albums|artists|podcasts))$/.test(
          w.attributes('data-testid')!,
        ),
      );
    expect(pages.map((w) => w.attributes('data-testid'))).toEqual([testid]);
  });

  it('lists the saved albums, and says so when there are none', async () => {
    bodies['/desktop/spotify/saved-albums'] = page([album]);
    const { wrapper } = await routed('/spotify/albums');
    expect(wrapper.get('[data-testid="spotify-section-albums"]').text()).toContain('Test Album');
    wrapper.unmount();
    bodies['/desktop/spotify/saved-albums'] = page([]);
    const empty = await routed('/spotify/albums');
    expect(empty.wrapper.get('[data-testid="spotify-section-empty"]').text()).toBe(
      'You have no saved albums.',
    );
  });

  describe('Podcasts', () => {
    const show = (n: number) => ({
      uri: `spotify:show:${String(n).padStart(22, '0')}`,
      name: `Show ${n}`,
      coverUrl: '',
      url: '',
    });

    it('lists the saved shows and pages by offset', async () => {
      bodies['/desktop/spotify/saved-shows'] = {
        items: [show(1), show(2)],
        total: 3,
        hasMore: true,
        next: 2,
      };
      bodies['/desktop/spotify/saved-shows?offset=2'] = page([show(3)]);
      const { wrapper, fetchMock } = await routed('/spotify/podcasts');
      const section = wrapper.get('[data-testid="spotify-section-podcasts"]');
      expect(section.text()).toContain('Show 1');
      expect(section.text()).toContain('Show 2');
      expect(section.text()).not.toContain('Show 3');
      await section.get('[data-testid="spotify-home-more"]').trigger('click');
      await flushPromises();
      expect(fetchMock.mock.calls.map(([u]) => u)).toContain(
        '/desktop/spotify/saved-shows?offset=2',
      );
      expect(section.text()).toContain('Show 3');
      expect(section.find('[data-testid="spotify-home-more"]').exists()).toBe(false);
    });

    it('opens a show from its card', async () => {
      bodies['/desktop/spotify/saved-shows'] = page([show(1)]);
      contextBody = {
        uri: show(1).uri,
        type: 'show',
        name: 'Show 1',
        owner: '',
        coverUrl: '',
        url: '',
        total: 0,
        tracks: [],
        unavailable: '',
      };
      const { wrapper } = await routed('/spotify/podcasts');
      await wrapper.get('[data-testid="spotify-section-card"] button').trigger('click');
      await flushPromises();
      expect(useSpotifyBrowse().current.value).toMatchObject({ type: 'show', uri: show(1).uri });
      expect(wrapper.get('[data-testid="spotify-detail"] h2').text()).toBe('Show 1');
    });

    it('fetches the list again when Back returns from a show that was saved', async () => {
      bodies['/desktop/spotify/saved-shows'] = page([show(1)]);
      bodies['/desktop/spotify/library'] = {};
      bodies[`/desktop/spotify/library/contains?uris=${encodeURIComponent(show(2).uri)}`] = {
        saved: [false],
      };
      contextBody = {
        uri: show(2).uri,
        type: 'show',
        name: 'Show 2',
        owner: '',
        coverUrl: '',
        url: '',
        total: 0,
        tracks: [],
        unavailable: '',
      };
      const { wrapper, fetchMock } = await routed('/spotify/podcasts');
      const asked = () =>
        fetchMock.mock.calls.filter(([u]) => u === '/desktop/spotify/saved-shows').length;
      expect(asked()).toBe(1);
      // An opened show replaces the section, which unmounts its list.
      useSpotifyBrowse().openShow(show(2));
      await flushPromises();
      expect(wrapper.find('[data-testid="spotify-section-podcasts"]').exists()).toBe(false);
      bodies['/desktop/spotify/saved-shows'] = page([show(1), show(2)]);
      await wrapper.get('[data-testid="spotify-detail-keep"]').trigger('click');
      await flushPromises();
      await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
      await flushPromises();
      expect(asked()).toBe(2);
      expect(wrapper.get('[data-testid="spotify-section-podcasts"]').text()).toContain('Show 2');
    });

    it('says so when there are no saved shows', async () => {
      bodies['/desktop/spotify/saved-shows'] = page([]);
      const empty = await routed('/spotify/podcasts');
      expect(empty.wrapper.get('[data-testid="spotify-section-empty"]').text()).toBe(
        'You have no saved shows.',
      );
    });
  });

  describe('Following', () => {
    const artist = (n: number) => ({
      uri: `spotify:artist:${String(n).padStart(22, '0')}`,
      name: `Followed ${n}`,
      coverUrl: '',
      url: '',
    });
    const cursorPage = (items: unknown[], nextCursor = '') => ({
      unavailable: '',
      page: { items, total: items.length, hasMore: !!nextCursor, nextCursor },
    });
    const following = (w: VueWrapper) => w.get('[data-testid="spotify-home-section-following"]');

    it('lists the followed artists after the top ones, and pages by the cursor', async () => {
      const after = '0000000000000000000002';
      bodies['/desktop/spotify/top-artists'] = { unavailable: '', page: page([artist(9)]) };
      bodies['/desktop/spotify/followed-artists'] = cursorPage([artist(1), artist(2)], after);
      bodies[`/desktop/spotify/followed-artists?after=${after}`] = cursorPage([artist(3)]);
      const { wrapper, fetchMock } = await routed('/spotify/artists');
      const section = wrapper.get('[data-testid="spotify-section-artists"]');
      expect(section.findAll('h2').map((h) => h.text())).toEqual(['Top artists', 'Following']);
      expect(following(wrapper).text()).toContain('Followed 1');
      expect(following(wrapper).text()).toContain('Followed 2');
      expect(following(wrapper).text()).not.toContain('Followed 3');
      await following(wrapper).get('[data-testid="spotify-home-more"]').trigger('click');
      await flushPromises();
      expect(fetchMock.mock.calls.map(([u]) => u)).toContain(
        `/desktop/spotify/followed-artists?after=${after}`,
      );
      expect(following(wrapper).text()).toContain('Followed 3');
      expect(following(wrapper).find('[data-testid="spotify-home-more"]').exists()).toBe(false);
    });

    it('fetches the list again when Back returns from an artist that was unfollowed', async () => {
      bodies['/desktop/spotify/top-artists'] = { unavailable: '', page: page([artist(9)]) };
      bodies['/desktop/spotify/followed-artists'] = cursorPage([artist(1), artist(2)]);
      bodies['/desktop/spotify/library'] = {};
      contextBody = { ...artist(2), type: 'artist', tracks: [], total: 0 };
      const { wrapper, fetchMock } = await routed('/spotify/artists');
      const asked = () =>
        fetchMock.mock.calls.filter(([u]) => u === '/desktop/spotify/followed-artists').length;
      expect(asked()).toBe(1);
      // An opened artist replaces the section, which unmounts its list.
      useSpotifyBrowse().openArtist(artist(2));
      await flushPromises();
      expect(wrapper.find('[data-testid="spotify-section-artists"]').exists()).toBe(false);
      bodies['/desktop/spotify/followed-artists'] = cursorPage([artist(1)]);
      const library = wrapper.vm.$.appContext.app.runWithContext(() => useSpotifyLibrary());
      await library.setItemSaved(artist(2).uri, 'artist', false);
      await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
      await flushPromises();
      expect(asked()).toBe(2);
      expect(following(wrapper).text()).toContain('Followed 1');
      expect(following(wrapper).text()).not.toContain('Followed 2');
    });

    it('says so when the account follows no artists', async () => {
      bodies['/desktop/spotify/top-artists'] = { unavailable: '', page: page([artist(9)]) };
      bodies['/desktop/spotify/followed-artists'] = cursorPage([]);
      const { wrapper } = await routed('/spotify/artists');
      expect(following(wrapper).get('[data-testid="spotify-section-empty"]').text()).toBe(
        'You follow no artists.',
      );
    });

    it('shows the reconnect notice when the sign-in lacks the scope', async () => {
      bodies['/desktop/spotify/top-artists'] = { unavailable: '', page: page([artist(9)]) };
      bodies['/desktop/spotify/followed-artists'] = {
        unavailable: 'reconnect',
        page: { items: [], total: 0, hasMore: false, nextCursor: '' },
      };
      const { wrapper } = await routed('/spotify/artists');
      expect(following(wrapper).find('[data-testid="spotify-allow-access"]').exists()).toBe(true);
    });
  });

  it('marks the current section in the tab strip', async () => {
    const { wrapper } = await routed('/spotify/albums');
    const links = wrapper.get(tabs).findAll('a');
    expect(links.map((a) => a.text())).toEqual([
      'Home',
      'Playlists',
      'Liked Songs',
      'Albums',
      'Artists',
      'Podcasts',
    ]);
    expect(links.map((a) => a.attributes('href'))).toEqual([
      '/spotify',
      '/spotify/playlists',
      '/spotify/liked',
      '/spotify/albums',
      '/spotify/artists',
      '/spotify/podcasts',
    ]);
    const current = links.filter((a) => a.attributes('aria-current') === 'page');
    expect(current.map((a) => a.text())).toEqual(['Albums']);
  });

  it('clears an opened album and the term when a section is clicked', async () => {
    const { wrapper, router } = await routed('/spotify/albums');
    useSpotifySearch().text.value = 'sine';
    useSpotifyBrowse().openAlbum(album);
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-section-albums"]').exists()).toBe(false);
    await wrapper.get(tabs).findAll('a')[1]!.trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/spotify/playlists');
    expect(useSpotifyBrowse().current.value).toBeUndefined();
    expect(useSpotifySearch().text.value).toBe('');
    expect(wrapper.find('[data-testid="spotify-section-playlists"]').exists()).toBe(true);
  });

  it("clears an opened album on the browser's Back to another section", async () => {
    const { wrapper, router } = await routed('/spotify/playlists');
    await router.push('/spotify/albums');
    await flushPromises();
    useSpotifyBrowse().openAlbum(album);
    await flushPromises();
    router.back();
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/spotify/playlists');
    expect(useSpotifyBrowse().current.value).toBeUndefined();
    expect(wrapper.find('[data-testid="spotify-section-playlists"]').exists()).toBe(true);
  });

  it('returns to the section on Back from an opened album', async () => {
    contextBody = { ...album, type: 'album', tracks: [], total: 0 };
    const { wrapper } = await routed('/spotify/albums');
    useSpotifyBrowse().openAlbum(album);
    await flushPromises();
    await wrapper.get('[data-testid="spotify-detail-back"]').trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-section-albums"]').exists()).toBe(true);
  });

  const withBar = defineComponent(() => () => [h(Routed), h(NowPlayingBar)]);
  const playingAlbum = () =>
    state({
      account: connected,
      player: {
        device: { id: 'dev-1', name: 'WiiM', type: 'Speaker', volume: 40, restricted: false },
        playing: true,
        track: {
          uri: 'spotify:track:0000000000000000000001',
          name: 'Sine 1',
          artists: ['Test Artist'],
          album: 'Test Album',
          coverUrl: '',
          durationMs: 180_000,
          url: '',
        },
        context: { uri: album.uri, type: 'album' },
        positionMs: 0,
        shuffle: false,
        repeat: 'off',
      },
    });

  it("shows what plays on the player bar's click from a section, not the home", async () => {
    contextBody = { ...album, owner: '', total: 0, tracks: [], unavailable: '' };
    const { wrapper, router } = await setup(playingAlbum(), {}, withBar, '/spotify/albums');
    const title = wrapper.findAll('a').find((a) => a.text() === 'Sine 1')!;
    await title.trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/spotify');
    expect(wrapper.find('[data-testid="spotify-home"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(true);
    // A section picked afterwards clears it again.
    await wrapper.get(tabs).findAll('a')[3]!.trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-section-albums"]').exists()).toBe(true);
  });

  it("leaves the next section change alone after a player bar click it doesn't follow", async () => {
    const { wrapper, router } = await setup(playingAlbum(), {}, withBar, '/spotify/albums');
    const title = wrapper.findAll('a').find((a) => a.text() === 'Sine 1')!;
    await title.trigger('click', { ctrlKey: true });
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/spotify/albums');
    await wrapper.get(tabs).findAll('a')[1]!.trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-section-playlists"]').exists()).toBe(true);
  });

  it("shows what plays on the player bar's click from the home, and Home clears it", async () => {
    contextBody = { ...album, owner: '', total: 0, tracks: [], unavailable: '' };
    const { wrapper, router } = await setup(playingAlbum(), {}, withBar, '/spotify');
    const title = wrapper.findAll('a').find((a) => a.text() === 'Sine 1')!;
    await title.trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/spotify');
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(true);
    await wrapper.get(tabs).findAll('a')[0]!.trigger('click');
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-detail"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="spotify-home"]').exists()).toBe(true);
  });

  it("clears an opened album on the link to the section it's over", async () => {
    const { wrapper } = await routed('/spotify/albums');
    useSpotifySearch().text.value = 'sine';
    useSpotifyBrowse().openAlbum(album);
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-section-albums"]').exists()).toBe(false);
    await wrapper.get(tabs).findAll('a')[3]!.trigger('click');
    await flushPromises();
    expect(useSpotifyBrowse().current.value).toBeUndefined();
    expect(useSpotifySearch().text.value).toBe('');
    expect(wrapper.find('[data-testid="spotify-section-albums"]').exists()).toBe(true);
  });

  it('goes to /spotify with the home button', async () => {
    const { wrapper, router } = await routed('/spotify/artists');
    await wrapper.get('[data-testid="spotify-home-button"]').trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe('/spotify');
    expect(wrapper.find('[data-testid="spotify-home"]').exists()).toBe(true);
  });

  it('opens Liked Songs only once the account id is known', async () => {
    const { wrapper, fetchMock } = await routed('/spotify/liked', { ...connected, id: '' });
    const liked = wrapper.get('[data-testid="spotify-section-liked"]');
    expect(liked.find('[role="status"]').exists()).toBe(true);
    const asked = () =>
      fetchMock.mock.calls
        .map(([url]) => url)
        .filter((u) => u.startsWith('/desktop/spotify/context'));
    expect(asked()).toEqual([]);
    useSpotifyStore().state = state({ account: connected });
    await flushPromises();
    expect(asked()).toEqual([
      `/desktop/spotify/context?uri=${encodeURIComponent('spotify:user:listener:collection')}`,
    ]);
  });
});

describe('SpotifyView devices link', () => {
  it('sends device changes to the Devices page, with no device list of its own', async () => {
    const { wrapper } = await setup(
      state({
        account: { ...disconnected, configured: true, connected: true },
        devices: [device({ id: 'dev-wiim', name: 'WiiM' })],
      }),
      {},
      SpotifyView,
    );
    expect(wrapper.find('[data-device]').exists()).toBe(false);
    const link = wrapper.findAll('a').find((a) => a.text() === 'Devices')!;
    expect(link.attributes('href')).toBe('/devices#spotify');
    expect(wrapper.text()).toContain('pick a speaker in Devices.');
  });
});

describe('/spotify route', () => {
  async function open() {
    setActivePinia(createPinia());
    const auth = useAuthStore();
    auth.status = { enabled: false, setup: false };
    const { router } = await import('@/router');
    await router.push('/');
    await router.push('/spotify');
    return router.currentRoute.value.name;
  }

  it('redirects home outside the desktop app', async () => {
    expect(await open()).toBe('home');
  });

  it('opens in the desktop app', async () => {
    const meta = document.createElement('meta');
    meta.name = 'musicd-desktop-player';
    meta.content = 'slimproto:00:00:00:00:00:00';
    document.head.append(meta);
    expect(await open()).toBe('spotify');
  });
});

describe('Devices page: Spotify devices', () => {
  const connected = { ...disconnected, configured: true, connected: true };
  const section = '[aria-labelledby="spotify-devices-heading"]';

  it('shows a spinner, not "no devices", until the list is fetched', async () => {
    const { wrapper } = await setup(state({ account: connected, devices: null }));
    expect(wrapper.find(`${section} > [role="status"]`).exists()).toBe(true);
    expect(wrapper.get(section).text()).not.toContain('No Spotify Connect devices');
  });

  it('says there are none once an empty list is fetched', async () => {
    const { wrapper } = await setup(state({ account: connected, devices: [] }));
    expect(wrapper.find(`${section} > [role="status"]`).exists()).toBe(false);
    expect(wrapper.get(section).text()).toContain('No Spotify Connect devices');
    expect(wrapper.get(section).text()).not.toContain('audio quality');
  });

  it('says where audio quality is set when devices are listed', async () => {
    const { wrapper } = await setup(
      state({ account: connected, devices: [device({ name: 'Kitchen' })] }),
    );
    expect(wrapper.get(section).text()).toContain(
      "Set each device's audio quality, Lossless included, in the Spotify app.",
    );
  });

  it("shows the error in the spinner's place when fetching fails", async () => {
    const { wrapper } = await setup(
      state({ account: { ...connected, error: "Spotify didn't answer" }, devices: null }),
    );
    expect(wrapper.find(`${section} > [role="status"]`).exists()).toBe(false);
    expect(wrapper.get(section).text()).toContain("Spotify didn't answer");
    expect(wrapper.get(section).text()).not.toContain('No Spotify Connect devices');
    expect(wrapper.text().split("Spotify didn't answer")).toHaveLength(2);
  });

  it('scrolls to the section when the page opens at #spotify', async () => {
    const scroll = vi.fn();
    const proto = HTMLElement.prototype as { scrollIntoView: (o?: unknown) => void };
    const original = proto.scrollIntoView;
    proto.scrollIntoView = scroll;
    try {
      await setup(
        state({ account: connected, devices: [] }),
        {},
        SpotifyDevices,
        '/devices#spotify',
      );
      expect(scroll).toHaveBeenCalledOnce();
    } finally {
      proto.scrollIntoView = original;
    }
  });

  it('keeps a fetched list when a later fetch fails', async () => {
    const { wrapper } = await setup(
      state({
        account: { ...connected, error: "Spotify didn't answer" },
        devices: [device({ name: 'Kitchen' })],
      }),
    );
    expect(wrapper.get(section).text()).toContain('Kitchen');
    expect(wrapper.text()).toContain("Spotify didn't answer");
  });
});
