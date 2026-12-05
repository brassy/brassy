import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { createMemoryHistory, createRouter } from 'vue-router';
import type {
  SpotifyContext as Context,
  SpotifyDevice,
  SpotifyRecent,
  SpotifyRecentEntry,
  SpotifyState,
  SpotifyTrack,
} from '@/api/types';
import { desktopNavigate } from '@/lib/desktop';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifyLastPlayed from './SpotifyLastPlayed.vue';

vi.mock('@/lib/desktop', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/lib/desktop')>()),
  desktopNavigate: vi.fn(),
}));

const albumUri = 'spotify:album:0000000000000000000001';
const playlistUri = 'spotify:playlist:0000000000000000000005';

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

const playedAt = '2026-12-05T10:00:00Z';

const fromAlbum: SpotifyRecentEntry = {
  track: track(2),
  playedAt,
  context: {
    uri: albumUri,
    type: 'album',
    name: 'Test Album',
    coverUrl: '',
    url: 'https://open.spotify.com/album/0000000000000000000001',
  },
};
const fromPlaylist: SpotifyRecentEntry = {
  track: track(12),
  playedAt,
  context: {
    uri: playlistUri,
    type: 'playlist',
    name: 'Mix',
    coverUrl: '',
    url: 'https://open.spotify.com/playlist/0000000000000000000005',
  },
};

const keptUri = 'spotify:playlist:0000000000000000000006';
const emptiedUri = 'spotify:playlist:0000000000000000000007';

const lists: Record<string, Context> = {
  [emptiedUri]: {
    uri: emptiedUri,
    type: 'playlist',
    name: 'Emptied',
    owner: 'Listener',
    coverUrl: '',
    url: '',
    total: 0,
    tracks: [],
    unavailable: '',
  },
  [keptUri]: {
    uri: keptUri,
    type: 'playlist',
    name: 'Kept',
    owner: 'Spotify',
    coverUrl: '',
    url: '',
    total: 0,
    tracks: null,
    unavailable: 'restricted',
  },
  [albumUri]: {
    uri: albumUri,
    type: 'album',
    name: 'Test Album',
    owner: 'Test Artist',
    coverUrl: '',
    url: 'https://open.spotify.com/album/0000000000000000000001',
    total: 3,
    tracks: [track(1), track(2), track(3)],
    unavailable: '',
  },
  [playlistUri]: {
    uri: playlistUri,
    type: 'playlist',
    name: 'Mix',
    owner: 'Listener',
    coverUrl: '',
    url: 'https://open.spotify.com/playlist/0000000000000000000005',
    total: 2,
    tracks: [track(11), track(12)],
    unavailable: '',
  },
};

const dev = (id: string, name: string, patch: Partial<SpotifyDevice> = {}): SpotifyDevice => ({
  id,
  name,
  type: 'Speaker',
  active: false,
  volume: 30,
  restricted: false,
  soloist: false,
  ...patch,
});

// The selected output is this computer's player, so the target is the Soloist when it is listed.
const soloist = dev('dev-mac', 'Test Mac', { soloist: true });

function state(devices: SpotifyDevice[] | null): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account: {
      configured: true,
      connected: true,
      user: 'Listener',
      error: '',
      redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
      reconnect: false,
    },
    player: null,
    devices,
  };
}

let wrapper: VueWrapper | undefined;
/** What POST /player/play answers. */
let playStatus = 204;

beforeEach(() => {
  localStorage.clear();
  playStatus = 204;
  const meta = document.createElement('meta');
  meta.name = 'musicd-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="musicd-desktop-player"]').forEach((m) => m.remove());
});

/** recent is what GET /recent answers: an answer, or a failure's status. */
async function setup(
  recent: SpotifyRecent | { status: number },
  devices: SpotifyDevice[] | null = [soloist],
) {
  const current = state(devices);
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const respond = (status: number, body?: unknown) =>
      Promise.resolve(new Response(body === undefined ? null : JSON.stringify(body), { status }));
    if (url === '/desktop/spotify/player/play') {
      return playStatus === 204
        ? respond(204)
        : Promise.resolve(new Response('Spotify said no', { status: playStatus }));
    }
    if (url === '/desktop/spotify/authorize') {
      return respond(200, { url: 'https://accounts.spotify.com/authorize?state=abc' });
    }
    if (init?.method === 'POST') return respond(204);
    if (url.startsWith('/desktop/spotify/state')) return respond(200, current);
    if (url === '/desktop/spotify/recent') {
      return 'status' in recent ? respond(recent.status, {}) : respond(200, recent);
    }
    if (url.startsWith('/desktop/spotify/context?uri=')) {
      const uri = decodeURIComponent(url.slice('/desktop/spotify/context?uri='.length));
      return lists[uri] ? respond(200, lists[uri]) : respond(404);
    }
    return respond(404);
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = current;
  const router = createRouter({
    history: createMemoryHistory(),
    routes: ['spotify', 'settings', 'devices'].map((name) => ({
      path: `/${name}`,
      name,
      component: { template: '<p />' },
    })),
  });
  await router.push('/spotify');
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  wrapper = mount(SpotifyLastPlayed, {
    global: { plugins: [pinia, router, [VueQueryPlugin, { queryClient }]] },
  });
  await flushPromises();
  const rows = () => wrapper!.findAll('[data-testid="spotify-context-row"]');
  const marked = () => rows().filter((r) => r.attributes('aria-current') === 'true');
  const covers = () => wrapper!.findAll('[data-testid="spotify-recent-item"]');
  const recentCalls = () =>
    fetchMock.mock.calls.filter(([url]) => url === '/desktop/spotify/recent').length;
  const posts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, init!.body ? JSON.parse(init!.body as string) : undefined]);
  return { wrapper, rows, marked, covers, recentCalls, posts };
}

describe('SpotifyLastPlayed', () => {
  it('shows the last entry, its track marked, with the recent ones below', async () => {
    const { wrapper, marked, covers } = await setup({
      unavailable: '',
      entries: [fromAlbum, fromPlaylist],
    });
    expect(wrapper.get('section').attributes('aria-label')).toBe('Last played on Spotify');
    expect(wrapper.get('h2').text()).toBe('Test Album');
    expect(wrapper.get('header').text()).toContain('Last played');
    expect(marked()).toHaveLength(1);
    expect(marked()[0]!.text()).toContain('Sine 2');
    expect(covers().map((c) => c.attributes('aria-label'))).toEqual([
      'Show Test Album',
      'Show Mix',
    ]);
    expect(covers().map((c) => c.attributes('aria-pressed'))).toEqual(['true', 'false']);
  });

  it('switches the view to a clicked cover, marking its track', async () => {
    const { wrapper, rows, marked, covers } = await setup({
      unavailable: '',
      entries: [fromAlbum, fromPlaylist],
    });
    await covers()[1]!.trigger('click');
    await flushPromises();
    expect(wrapper.get('h2').text()).toBe('Mix');
    expect(rows()).toHaveLength(2);
    expect(marked()[0]!.text()).toContain('Sine 12');
    expect(covers().map((c) => c.attributes('aria-pressed'))).toEqual(['false', 'true']);

    await covers()[0]!.trigger('click');
    await flushPromises();
    expect(wrapper.get('h2').text()).toBe('Test Album');
  });

  it('names an unnamed playlist "Playlist"', async () => {
    const unnamed = { ...fromPlaylist, context: { ...fromPlaylist.context!, name: '' } };
    const { covers } = await setup({ unavailable: '', entries: [fromAlbum, unnamed] });
    expect(covers()[1]!.attributes('aria-label')).toBe('Show Playlist');
  });

  it('gives a hint and no clicks when the selected output has no Spotify device', async () => {
    const { wrapper, rows, posts } = await setup({ unavailable: '', entries: [fromAlbum] }, [
      dev('dev-k', 'Kitchen'),
    ]);
    const hint = wrapper.get('[data-testid="spotify-target-hint"]');
    expect(hint.text()).toBe('Pick a Spotify speaker in Devices.');
    expect(hint.get('a').attributes('href')).toBe('/devices#spotify');
    expect(wrapper.text()).not.toContain('Start something');
    expect(rows()).toHaveLength(3);
    expect(rows()[0]!.attributes('role')).toBeUndefined();
    await rows()[0]!.trigger('click');
    await flushPromises();
    expect(posts()).toEqual([]);
  });

  it('plays a clicked track on the target, then fetches what played last again', async () => {
    const { wrapper, rows, posts, recentCalls } = await setup({
      unavailable: '',
      entries: [fromAlbum],
    });
    expect(wrapper.get('[data-testid="spotify-target-hint"]').text()).toBe(
      'Click a track to play it on Test Mac. Change',
    );
    expect(recentCalls()).toBe(1);
    await rows()[2]!.trigger('click');
    await flushPromises();
    expect(posts()[0]).toEqual([
      '/desktop/spotify/player/play',
      { contextUri: albumUri, offsetUri: track(3).uri, deviceId: 'dev-mac' },
    ]);
    expect(recentCalls()).toBe(2);
  });

  it('says nothing about clicks for a list it cannot show', async () => {
    const kept = {
      ...fromPlaylist,
      context: { ...fromPlaylist.context!, uri: keptUri, name: 'Kept' },
    };
    const { wrapper, rows } = await setup({ unavailable: '', entries: [kept] });
    expect(wrapper.text()).toContain("Spotify doesn't share this list's tracks with apps.");
    expect(rows()).toHaveLength(1);
    expect(wrapper.text()).not.toContain('Click a track');
    expect(wrapper.get('[data-testid="spotify-target-hint"]').text()).toContain(
      'Start something in the Spotify app',
    );
  });

  it('shows the track alone, with nothing to click, when its list is now empty', async () => {
    const emptied = {
      ...fromPlaylist,
      context: { ...fromPlaylist.context!, uri: emptiedUri, name: 'Emptied' },
    };
    const { wrapper, rows, marked } = await setup({ unavailable: '', entries: [emptied] });
    expect(rows()).toHaveLength(1);
    expect(marked()[0]!.text()).toContain('Sine 12');
    expect(rows()[0]!.attributes('role')).toBeUndefined();
    expect(wrapper.text()).not.toContain('Click a track');
    expect(wrapper.get('[data-testid="spotify-target-hint"]').text()).toContain(
      'Start something in the Spotify app',
    );
  });

  it('says where a click plays once the devices are listed', async () => {
    const { wrapper } = await setup({ unavailable: '', entries: [fromAlbum] }, null);
    expect(wrapper.find('[data-testid="spotify-target-hint"]').exists()).toBe(false);
    const spotify = useSpotifyStore();
    spotify.state = { ...spotify.state!, devices: [soloist] };
    await flushPromises();
    expect(wrapper.get('[data-testid="spotify-target-hint"]').text()).toBe(
      'Click a track to play it on Test Mac. Change',
    );
  });

  it('keeps what played last when the play fails', async () => {
    playStatus = 502;
    const { wrapper, rows, posts, recentCalls } = await setup({
      unavailable: '',
      entries: [fromAlbum],
    });
    await rows()[2]!.trigger('click');
    await flushPromises();
    expect(posts()).toHaveLength(1);
    expect(recentCalls()).toBe(1);
    expect(wrapper.get('h2').text()).toBe('Test Album');
  });

  it('shows a track from no context alone, with nothing to click', async () => {
    const bare = { track: track(4), playedAt, context: null };
    const { wrapper, rows } = await setup({ unavailable: '', entries: [bare] });
    expect(wrapper.get('h2').text()).toBe('Sine 4');
    expect(rows()).toHaveLength(1);
    expect(rows()[0]!.attributes('role')).toBeUndefined();
    expect(wrapper.find('[data-testid="spotify-recent-item"]').exists()).toBe(false);
    expect(wrapper.get('[data-testid="spotify-target-hint"]').text()).toContain(
      'Start something in the Spotify app, or pick a speaker in Devices.',
    );
  });

  it.each([
    ['an empty answer', { unavailable: '' as const, entries: [] }],
    ['a failed fetch', { status: 502 }],
  ])('falls back to "Nothing playing" on %s', async (_, recent) => {
    const { wrapper } = await setup(recent);
    expect(wrapper.text()).toContain('Nothing playing');
    expect(wrapper.text()).toContain('Start something in the Spotify app');
    expect(wrapper.find('[data-testid="spotify-context"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="spotify-allow-access"]').exists()).toBe(false);
  });

  it('asks a sign-in without the scope for access, in place of "Nothing playing"', async () => {
    const { wrapper } = await setup({ unavailable: 'reconnect', entries: [] });
    const allow = wrapper.get('[data-testid="spotify-allow-access"]');
    expect(allow.text()).toContain('Spotify needs your permission');
    expect(wrapper.text()).not.toContain('Nothing playing');
    expect(wrapper.text()).not.toContain('Start something in the Spotify app');
    expect(wrapper.find('[data-testid="spotify-target-hint"]').exists()).toBe(false);

    vi.mocked(desktopNavigate).mockClear();
    await allow.get('button').trigger('click');
    await flushPromises();
    expect(desktopNavigate).toHaveBeenCalledWith(
      'https://accounts.spotify.com/authorize?state=abc',
    );
  });
});
