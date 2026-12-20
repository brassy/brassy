import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState, SpotifyTrack } from '@/api/types';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import QueueView from './QueueView.vue';

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
  reconnect: false,
};

function track(n: number): SpotifyTrack {
  return {
    uri: `spotify:track:${String(n).padStart(22, '0')}`,
    name: `Song ${n}`,
    artists: ['Test Artist'],
    album: 'Test Album',
    coverUrl: 'https://example.com/cover.jpg',
    durationMs: 200_000,
    url: '',
  };
}

function accountState(): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account,
    player: {
      device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume: 40, restricted: false },
      playing: true,
      track: track(1),
      positionMs: 0,
      shuffle: false,
      repeat: 'off',
    },
    devices: [],
  };
}

function soloistState(upcoming: SpotifyTrack[]): SpotifyState {
  const { url: _, ...t } = track(1);
  return {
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
        track: t,
        positionMs: 0,
        volume: 50,
        shuffle: false,
        repeatContext: false,
        repeatTrack: false,
        upcoming: upcoming.map(({ url: _u, ...u }) => u),
      },
    },
    account: { ...account, connected: false },
    player: null,
    devices: [],
  };
}

function respond(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
}

let wrapper: VueWrapper | undefined;

function setup(
  state: SpotifyState | null,
  spotifyQueue: SpotifyTrack[] | string = [],
  brassyItems: unknown[] = [],
) {
  const fetchMock = vi.fn((url: string) => {
    if (url === '/desktop/spotify/queue') {
      return typeof spotifyQueue === 'string'
        ? Promise.resolve(new Response(spotifyQueue, { status: 502 }))
        : respond({ tracks: spotifyQueue });
    }
    if (url.includes('/queue'))
      return respond({ items: brassyItems, total: brassyItems.length, next: null });
    return respond({});
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  if (state) useSpotifyStore().state = state;
  wrapper = mount(QueueView, {
    global: {
      plugins: [
        pinia,
        [
          VueQueryPlugin,
          { queryClient: new QueryClient({ defaultOptions: { queries: { retry: false } } }) },
        ],
      ],
      stubs: { PlaylistNameDialog: true },
    },
  });
  return { wrapper, fetchMock };
}

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  vi.unstubAllGlobals();
});

const urls = (m: ReturnType<typeof vi.fn>) => m.mock.calls.map((c) => String(c[0]));

/** Switches the bar to Brassy as its switch does, which it offers only with a Brassy track. */
function switchToBrassy() {
  usePlayerStore().set({
    deviceId: useDevicesStore().activeId,
    state: 'paused',
    index: 0,
    queueLength: 1,
    positionMs: 0,
    positionAt: 0,
    durationMs: 5000,
    online: true,
    volume: 30,
    muted: false,
    shuffle: false,
    repeat: 'off',
    track: { title: 'Local', artist: 'A', codec: 'flac', lossless: true },
    rev: 1,
  } as never);
  useSourceStore().select('brassy');
}

describe('QueueView on Spotify', () => {
  it("lists the account's upcoming tracks, with no editing of Brassy's queue", async () => {
    const { wrapper, fetchMock } = setup(accountState(), [track(2), track(3)]);
    await flushPromises();
    expect(wrapper.get('[data-testid="spotify-queue"]').text()).toContain('Up next on Spotify');
    const rows = wrapper.findAll('[data-testid="spotify-queue-row"]');
    expect(rows.map((r) => r.text())).toEqual([
      expect.stringContaining('Song 2'),
      expect.stringContaining('Song 3'),
    ]);
    expect(wrapper.text()).toContain('Song 1');
    // Each row has its track menu and an upcoming one skips ahead; nothing removes, moves or clears.
    expect(
      wrapper.findAll('button').map((b) => b.attributes('aria-label') ?? b.attributes('title')),
    ).toEqual([
      expect.any(String),
      'Skip to Song 2',
      expect.any(String),
      'Skip to Song 3',
      expect.any(String),
    ]);
    expect(urls(fetchMock)).toContain('/desktop/spotify/queue');
    expect(urls(fetchMock).filter((u) => u.includes('/queue'))).toEqual(['/desktop/spotify/queue']);
  });

  it("lists the Soloist's pushed queue without fetching", async () => {
    const { wrapper, fetchMock } = setup(soloistState([track(2), track(3)]));
    await flushPromises();
    expect(wrapper.findAll('[data-testid="spotify-queue-row"]')).toHaveLength(2);
    expect(urls(fetchMock).filter((u) => u.includes('/queue'))).toEqual([]);
  });

  it('says so when nothing is queued', async () => {
    const { wrapper } = setup(accountState(), []);
    await flushPromises();
    expect(wrapper.text()).toContain('Nothing queued on Spotify.');
  });

  it('shows why the fetch failed', async () => {
    const { wrapper } = setup(accountState(), 'Spotify is unreachable');
    await flushPromises();
    expect(wrapper.get('[role="alert"]').text()).toContain('Spotify is unreachable');
  });
});

describe('QueueView on Brassy', () => {
  it("shows Brassy's queue when Spotify has no track", async () => {
    const { wrapper, fetchMock } = setup(null);
    await flushPromises();
    expect(wrapper.text()).toContain('The queue is empty');
    expect(wrapper.find('[data-testid="spotify-queue"]').exists()).toBe(false);
    expect(urls(fetchMock).some((u) => u.includes('/queue'))).toBe(true);
    expect(urls(fetchMock)).not.toContain('/desktop/spotify/queue');
  });
});

describe('QueueView switching sources', () => {
  it("fetches Brassy's queue only once the bar goes to Brassy", async () => {
    const { wrapper, fetchMock } = setup(accountState(), [track(2)]);
    await flushPromises();
    expect(urls(fetchMock).filter((u) => u.includes('/queue'))).toEqual(['/desktop/spotify/queue']);
    switchToBrassy();
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-queue"]').exists()).toBe(false);
    expect(wrapper.text()).toContain('The queue is empty');
    expect(urls(fetchMock).filter((u) => u.includes('/queue')).length).toBeGreaterThan(1);
  });

  it('closes the save dialog when the bar leaves Brassy', async () => {
    const item = { position: 0, track: { id: 1, title: 'Local', artist: 'A', album: 'B' } };
    const { wrapper } = setup(null, [], [item]);
    await flushPromises();
    await wrapper
      .findAll('button')
      .find((b) => b.text().includes('Save as playlist'))!
      .trigger('click');
    expect(wrapper.findComponent({ name: 'PlaylistNameDialog' }).exists()).toBe(true);
    useSpotifyStore().state = accountState();
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-queue"]').exists()).toBe(true);
    switchToBrassy();
    await flushPromises();
    expect(wrapper.find('[data-testid="spotify-queue"]').exists()).toBe(false);
    expect(wrapper.findComponent({ name: 'PlaylistNameDialog' }).exists()).toBe(false);
  });
});
