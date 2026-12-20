import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState } from '@/api/types';
import { useSpotifyStore } from '@/stores/spotify';
import SpotifyQueue from './SpotifyQueue.vue';

const track = (n: number) => ({
  uri: `spotify:track:00000000000000000000${String(n).padStart(2, '0')}`,
  name: `Sine ${n}`,
  artists: ['Test Artist'],
  album: 'Test Album',
  coverUrl: '',
  durationMs: 180_000,
});

const idle: SpotifyState = {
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
      track: track(1),
      upcoming: [track(2)],
      positionMs: 0,
      volume: 50,
      shuffle: false,
      repeatContext: false,
      repeatTrack: false,
    },
  },
  account: {
    configured: true,
    connected: true,
    user: 'Listener',
    error: '',
    redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
    reconnect: false,
  },
  player: null,
  devices: [
    { id: 'dev-2', name: 'Kitchen', type: 'Speaker', active: false, volume: 30 },
    { id: 'dev-mac', name: 'Test Mac', type: 'Computer', active: false, volume: 50 },
  ].map((d) => ({ ...d, restricted: false, soloist: d.id === 'dev-mac' })),
};

afterEach(() => vi.unstubAllGlobals());

describe('SpotifyQueue', () => {
  it("lists the Soloist's queue only while its paused track waits there", async () => {
    const fetchMock = vi.fn((_url: string) => Promise.resolve(new Response('{}', { status: 200 })));
    vi.stubGlobal('fetch', fetchMock);
    const pinia = createPinia();
    setActivePinia(pinia);
    const spotify = useSpotifyStore();
    spotify.state = idle;
    const w = mount(SpotifyQueue, {
      global: { plugins: [pinia, [VueQueryPlugin, { queryClient: new QueryClient() }]] },
    });
    const rows = () => w.findAll('[data-testid="spotify-queue-row"]');
    expect(rows()).toHaveLength(1);

    spotify.setStart('dev-2');
    await flushPromises();
    expect(w.get('header').text()).toContain('Kitchen');
    expect(rows()).toHaveLength(0);
    expect(w.text()).toContain('Nothing queued on Spotify.');
    expect(fetchMock.mock.calls.some(([url]) => url.includes('/queue'))).toBe(false);
    w.unmount();
  });

  it('skips ahead to a clicked row, one Next at a time', async () => {
    const fetchMock = vi.fn((_url: string, _init?: RequestInit) =>
      Promise.resolve(new Response('{}', { status: 200 })),
    );
    vi.stubGlobal('fetch', fetchMock);
    const pinia = createPinia();
    setActivePinia(pinia);
    const spotify = useSpotifyStore();
    spotify.state = {
      ...idle,
      soloist: {
        ...idle.soloist,
        snapshot: { ...idle.soloist.snapshot!, upcoming: [track(2), track(3), track(4)] },
      },
    };
    const w = mount(SpotifyQueue, {
      global: { plugins: [pinia, [VueQueryPlugin, { queryClient: new QueryClient() }]] },
    });
    const skips = w.findAll('[data-testid="spotify-queue-skip"]');
    expect(skips.map((b) => b.attributes('aria-label'))).toEqual([
      'Skip to Sine 2',
      'Skip to Sine 3',
      'Skip to Sine 4',
    ]);
    await w.findAll('[data-testid="spotify-queue-row"]')[2]!.trigger('click');
    await flushPromises();
    const sent = fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, JSON.parse(String(init!.body))]);
    expect(sent).toEqual(
      Array.from({ length: 3 }, () => ['/desktop/spotify/soloist', { command: 'skip_next' }]),
    );
    w.unmount();
  });
});
