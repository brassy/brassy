import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState } from '@/api/types';
import { spotifyUrl, useSpotifyStore } from './spotify';

const account = {
  configured: true,
  connected: true,
  user: 'Listener',
  error: '',
  redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
};

function state(patch: Partial<SpotifyState> = {}): SpotifyState {
  return {
    soloist: {
      mode: 'off',
      state: 'off',
      deviceName: 'Test Mac',
      remote: false,
      snapshot: null,
    },
    account,
    player: {
      device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume: 40 },
      playing: true,
      track: {
        uri: 'spotify:track:0000000000000000000001',
        name: 'Sine',
        artists: ['Test Artist'],
        album: 'Test Album',
        coverUrl: '',
        durationMs: 200_000,
        url: 'https://open.spotify.com/track/0000000000000000000001',
      },
      positionMs: 10_000,
      shuffle: false,
      repeat: 'off',
    },
    devices: [],
    ...patch,
  };
}

const soloistState = (): SpotifyState =>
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
        track: {
          uri: 'spotify:track:0000000000000000000002',
          name: 'Square',
          artists: null,
          album: '',
          coverUrl: '',
          durationMs: 100_000,
        },
        positionMs: 5_000,
        volume: 70,
        shuffle: true,
        repeatContext: true,
        repeatTrack: true,
      },
    },
  });

let current: SpotifyState;
let fetchMock: ReturnType<typeof vi.fn>;
let visibility: DocumentVisibilityState;

function inApp() {
  const meta = document.createElement('meta');
  meta.name = 'musicd-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
}

function setVisibility(v: DocumentVisibilityState) {
  visibility = v;
  document.dispatchEvent(new Event('visibilitychange'));
}

const stateCalls = () =>
  fetchMock.mock.calls.filter(([url]) => url === '/desktop/spotify/state').length;
const posts = () =>
  fetchMock.mock.calls
    .filter(([, init]) => init?.method === 'POST')
    .map(([url, init]) => [url, JSON.parse(init.body)]);

beforeEach(() => {
  setActivePinia(createPinia());
  vi.useFakeTimers();
  current = state();
  visibility = 'visible';
  vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
  fetchMock = vi.fn((_url: string, init?: RequestInit) =>
    Promise.resolve(
      init?.method === 'POST'
        ? new Response(null, { status: 204 })
        : new Response(JSON.stringify(current), { status: 200 }),
    ),
  );
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  useSpotifyStore().stop();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.head.querySelectorAll('meta[name="musicd-desktop-player"]').forEach((m) => m.remove());
});

describe('spotify store polling', () => {
  it('never polls outside the desktop app', async () => {
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(fetchMock).not.toHaveBeenCalled();
    expect(s.state).toBeNull();
  });

  it('polls every second only while the window is visible, until stopped', async () => {
    inApp();
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(stateCalls()).toBe(4); // at once, then each second
    expect(s.state?.account.user).toBe('Listener');

    setVisibility('hidden');
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(4);

    setVisibility('visible');
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateCalls()).toBe(6);

    s.stop();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(6);
  });

  it('keeps the last state and reports a failed poll', async () => {
    inApp();
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(0);
    fetchMock.mockImplementation(() =>
      Promise.resolve(new Response('Spotify service is down', { status: 502 })),
    );
    await vi.advanceTimersByTimeAsync(1_000);
    expect(s.error).toBe('Spotify service is down');
    expect(s.state?.account.user).toBe('Listener');
  });
});

describe('spotify store progress', () => {
  it('counts on between polls while playing, from the first of repeated readings', async () => {
    inApp();
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(s.positionMs).toBe(10_000);
    // The app answers the same reading until its next Web API poll: no jump back.
    await vi.advanceTimersByTimeAsync(1_500);
    expect(s.positionMs).toBe(11_500);

    current = state({ player: { ...state().player!, positionMs: 12_000 } });
    await vi.advanceTimersByTimeAsync(500);
    expect(s.positionMs).toBe(12_000);
  });

  it('stands still while paused and stops at the duration', async () => {
    inApp();
    current = state({ player: { ...state().player!, playing: false } });
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(3_000);
    expect(s.positionMs).toBe(10_000);

    current = state({ player: { ...state().player!, positionMs: 199_500 } });
    await vi.advanceTimersByTimeAsync(3_000);
    expect(s.positionMs).toBe(200_000);
  });
});

describe('spotify store sources', () => {
  it("shows the Soloist's snapshot without an account and controls Soloist", async () => {
    inApp();
    current = soloistState();
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toMatchObject({
      source: 'soloist',
      deviceName: 'Test Mac',
      volume: 70,
      shuffle: true,
      repeat: 'track',
      track: {
        name: 'Square',
        artists: [],
        url: 'https://open.spotify.com/track/0000000000000000000002',
      },
    });
    await s.next();
    await s.seek(1234.4);
    await s.setRepeat('context');
    await s.setRepeat('track');
    await s.setRepeat('off');
    expect(posts()).toEqual([
      ['/desktop/spotify/soloist', { command: 'skip_next' }],
      ['/desktop/spotify/soloist', { command: 'seek', positionMs: 1234 }],
      ['/desktop/spotify/soloist', { command: 'set_repeat_track', enabled: false }],
      ['/desktop/spotify/soloist', { command: 'set_repeat_context', enabled: true }],
      // Repeating the track leaves the context switch alone.
      ['/desktop/spotify/soloist', { command: 'set_repeat_track', enabled: true }],
      ['/desktop/spotify/soloist', { command: 'set_repeat_track', enabled: false }],
      ['/desktop/spotify/soloist', { command: 'set_repeat_context', enabled: false }],
    ]);
  });

  it("shows and controls the account's playback once one is connected", async () => {
    inApp();
    current = { ...soloistState(), account, player: state().player };
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toMatchObject({ source: 'account', deviceName: 'Living room' });
    await s.next();
    await s.setVolume(140);
    await s.transfer('dev-2');
    expect(posts()).toEqual([
      ['/desktop/spotify/player/next', {}],
      ['/desktop/spotify/player/volume', { volume: 100 }],
      ['/desktop/spotify/transfer', { deviceId: 'dev-2', play: true }],
    ]);
  });

  it('shows nothing playing when the account plays nothing', async () => {
    inApp();
    current = { ...soloistState(), account, player: null };
    const s = useSpotifyStore();
    s.start();
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toBeNull();
  });
});

describe('spotifyUrl', () => {
  it('links the items open.spotify.com has, and nothing else', () => {
    expect(spotifyUrl('spotify:track:0000000000000000000001')).toBe(
      'https://open.spotify.com/track/0000000000000000000001',
    );
    expect(spotifyUrl('spotify:episode:00000000000000000000aB')).toBe(
      'https://open.spotify.com/episode/00000000000000000000aB',
    );
    expect(spotifyUrl('spotify:local:Artist:Album:Title:180')).toBe('');
    expect(spotifyUrl('spotify:track:../x')).toBe('');
    expect(spotifyUrl('')).toBe('');
  });
});
