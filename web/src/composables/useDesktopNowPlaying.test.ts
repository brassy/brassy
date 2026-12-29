import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { effectScope, nextTick, type EffectScope } from 'vue';
import type { Session, SpotifyState } from '@/api/types';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useDesktopNowPlaying } from './useDesktopNowPlaying';
import { useNowPlayingSource } from './useNowPlayingSource';

const router = vi.hoisted(() => ({
  hasRoute: (name: string) => name === 'settings',
  push: vi.fn(() => Promise.resolve()),
}));
vi.mock('vue-router', async (original) => ({
  ...(await original<typeof import('vue-router')>()),
  useRouter: () => router,
}));

class FakeSocket {
  static OPEN = 1;
  static all: FakeSocket[] = [];
  readyState = 0;
  sent: Record<string, unknown>[] = [];
  onopen: (() => void) | null = null;
  onmessage: ((e: { data: string }) => void) | null = null;
  onclose: ((e: { code: number }) => void) | null = null;
  constructor(public url: string) {
    FakeSocket.all.push(this);
  }
  send(data: string) {
    this.sent.push(JSON.parse(data));
  }
  close() {
    this.readyState = 3;
  }
  open() {
    this.readyState = FakeSocket.OPEN;
    this.onopen?.();
  }
  command(c: object) {
    this.onmessage?.({ data: JSON.stringify(c) });
  }
  drop(code = 1006) {
    this.readyState = 3;
    this.onclose?.({ code });
  }
}

function inApp() {
  const meta = document.createElement('meta');
  meta.name = 'brassy-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
}

let rev = 0;
function session(state: string, patch: Partial<Session> = {}): Session {
  return {
    deviceId: useDevicesStore().activeId,
    state,
    index: 0,
    queueLength: 1,
    positionMs: 0,
    positionAt: 1,
    durationMs: 200_000,
    online: true,
    volume: 30,
    muted: false,
    shuffle: false,
    repeat: 'off',
    track: {
      title: 'Local',
      artist: 'Someone',
      album: 'Record',
      codec: 'flac',
      lossless: true,
      artwork: { id: 7 },
    },
    rev: ++rev,
    ...patch,
  } as never;
}

function spotifyState(patch: Partial<NonNullable<SpotifyState['player']>> = {}): SpotifyState {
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
    player: {
      device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume: 40, restricted: false },
      playing: true,
      track: {
        uri: 'spotify:track:0000000000000000000001',
        name: 'Sine',
        artists: ['Test Artist', 'Guest'],
        album: 'Test Album',
        coverUrl: 'https://i.scdn.co/image/cover',
        durationMs: 200_000,
        url: 'https://open.spotify.com/track/0000000000000000000001',
      },
      positionMs: 10_000,
      shuffle: false,
      repeat: 'off',
      ...patch,
    },
    devices: [],
  };
}

let fetchMock: ReturnType<typeof vi.fn>;
let scope: EffectScope;

const calls = () => fetchMock.mock.calls.map(([url]) => url as string);
const sock = () => FakeSocket.all.at(-1)!;
/** Starts the bridge, with its socket open, and runs its first send. */
function start() {
  scope = effectScope();
  scope.run(() => useDesktopNowPlaying());
  sock().open();
  return sock();
}
const settle = () => vi.advanceTimersByTimeAsync(200);

beforeEach(() => {
  localStorage.clear();
  setActivePinia(createPinia());
  vi.useFakeTimers();
  connected.value = true;
  FakeSocket.all = [];
  router.push.mockClear();
  fetchMock = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));
  vi.stubGlobal('fetch', fetchMock);
  vi.stubGlobal('WebSocket', FakeSocket);
});

afterEach(() => {
  scope?.stop();
  connected.value = false;
  vi.useRealTimers();
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove());
});

describe('useDesktopNowPlaying', () => {
  it('opens nothing outside the desktop app', () => {
    scope = effectScope();
    scope.run(() => useDesktopNowPlaying());
    expect(FakeSocket.all).toEqual([]);
  });

  it('sends the track with its artist, album and art, without the bar suffixes', async () => {
    inApp();
    usePlayerStore().set(session('playing', { positionMs: 5_000, detached: true } as never));
    const s = start();
    expect(s.url).toMatch(/^ws:\/\/.*\/desktop\/nowplaying$/);
    expect(s.sent).toHaveLength(1);
    expect(s.sent[0]).toMatchObject({
      type: 'state',
      title: 'Local',
      artist: 'Someone',
      album: 'Record',
      durationMs: 200_000,
      playing: true,
      art: { brassyId: 7 },
    });
  });

  it('sends a Spotify track with its artists joined and its cover', async () => {
    inApp();
    useSpotifyStore().state = spotifyState();
    await nextTick();
    const s = start();
    expect(s.sent[0]).toMatchObject({
      title: 'Sine',
      artist: 'Test Artist, Guest',
      album: 'Test Album',
      art: { spotifyUrl: 'https://i.scdn.co/image/cover' },
    });
    expect(s.sent[0]).not.toHaveProperty('art.brassyId');
  });

  it('sends nothing for a ticking position, and a jump of 10 s', async () => {
    inApp();
    const player = usePlayerStore();
    player.set(session('playing'));
    const s = start();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(s.sent).toHaveLength(1);

    player.set(session('playing', { positionMs: 60_000, positionAt: Date.now() }));
    await settle();
    expect(s.sent).toHaveLength(2);
    expect(s.sent[1]).toMatchObject({ positionMs: 60_000, playing: true });
  });

  it('sends a pause, and a null title when nothing is loaded', async () => {
    inApp();
    const player = usePlayerStore();
    player.set(session('playing'));
    const s = start();
    player.set(session('paused'));
    await settle();
    expect(s.sent.at(-1)).toMatchObject({ playing: false });

    player.set(session('paused', { track: null }));
    await settle();
    expect(s.sent.at(-1)).toMatchObject({ title: null });
  });

  it('acts on play only when not playing or loading, and on pause only when it plays', async () => {
    inApp();
    const player = usePlayerStore();
    player.set(session('playing'));
    const s = start();

    s.command({ cmd: 'play' });
    await settle();
    expect(calls().filter((u) => u.includes('/play'))).toEqual([]);

    player.set(session('loading'));
    await nextTick();
    s.command({ cmd: 'play' });
    await settle();
    expect(calls().filter((u) => u.includes('/play'))).toEqual([]);
    s.command({ cmd: 'pause' });
    await settle();
    expect(calls().filter((u) => u.includes('/pause'))).toHaveLength(1);

    player.set(session('paused'));
    await nextTick();
    s.command({ cmd: 'pause' });
    await settle();
    expect(calls().filter((u) => u.includes('/pause'))).toHaveLength(1);
    s.command({ cmd: 'play' });
    await settle();
    expect(calls().filter((u) => u.includes('/play'))).toHaveLength(1);
  });

  it('runs toggle, next, previous and seek like the bar', async () => {
    inApp();
    usePlayerStore().set(session('playing'));
    const s = start();
    s.command({ cmd: 'next' });
    s.command({ cmd: 'previous' });
    s.command({ cmd: 'seek', positionMs: 42_000 });
    s.command({ cmd: 'toggle' });
    await settle();
    const u = calls();
    expect(u.some((x) => x.includes('/next'))).toBe(true);
    expect(u.some((x) => x.includes('/previous'))).toBe(true);
    expect(u.some((x) => x.includes('/seek'))).toBe(true);
    expect(u.some((x) => x.includes('/pause'))).toBe(true);
  });

  it('drops commands while the controls wait', async () => {
    inApp();
    usePlayerStore().set(session('playing'));
    const s = start();
    connected.value = false;
    await nextTick();
    s.command({ cmd: 'next' });
    s.command({ cmd: 'toggle' });
    await settle();
    expect(calls().filter((u) => /\/(next|pause)/.test(u))).toEqual([]);
  });

  it('opens a known page for the menu, also while the controls wait', async () => {
    inApp();
    const s = start();
    connected.value = false;
    await nextTick();
    s.command({ cmd: 'open', page: 'settings' });
    s.command({ cmd: 'open', page: 'nowhere' });
    s.command({ cmd: 'open' });
    expect(router.push.mock.calls).toEqual([[{ name: 'settings' }]]);
  });

  it('reconnects with a growing wait, and not after being replaced', async () => {
    inApp();
    usePlayerStore().set(session('playing'));
    const s = start();
    s.drop();
    expect(FakeSocket.all).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(FakeSocket.all).toHaveLength(2);

    sock().drop();
    await vi.advanceTimersByTimeAsync(1_999);
    expect(FakeSocket.all).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(FakeSocket.all).toHaveLength(3);

    sock().open();
    expect(sock().sent).toHaveLength(1); // the state at once on a new connection
    sock().drop(4000);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(FakeSocket.all).toHaveLength(3);
  });
});

describe('useDesktopNowPlaying on Spotify', () => {
  let visibility: DocumentVisibilityState;
  let polled: SpotifyState;
  const stateCalls = () => calls().filter((u) => u.startsWith('/desktop/spotify/state')).length;
  const posts = () => fetchMock.mock.calls.filter(([, i]) => i?.method === 'POST').length;

  beforeEach(() => {
    visibility = 'visible';
    vi.spyOn(document, 'visibilityState', 'get').mockImplementation(() => visibility);
    polled = spotifyState();
    fetchMock.mockImplementation((_url: string, init?: RequestInit) =>
      Promise.resolve(
        init?.method === 'POST'
          ? new Response(null, { status: 204 })
          : new Response(JSON.stringify(polled), { status: 200 }),
      ),
    );
  });

  async function onSpotify() {
    inApp();
    const bar = useNowPlayingSource();
    useSpotifyStore().state = polled;
    await nextTick();
    expect(bar.state.value.kind).toBe('spotify');
    const s = start();
    await vi.advanceTimersByTimeAsync(0);
    return s;
  }

  it('pauses a playing track and leaves a paused one', async () => {
    const s = await onSpotify();
    s.command({ cmd: 'pause' });
    await settle();
    expect(posts()).toBe(1);

    polled = spotifyState({ playing: false });
    await vi.advanceTimersByTimeAsync(2_000);
    s.command({ cmd: 'pause' });
    await settle();
    expect(posts()).toBe(1);
  });

  it('keeps polling while the window is hidden, until the page is replaced', async () => {
    const s = await onSpotify();
    visibility = 'hidden';
    document.dispatchEvent(new Event('visibilitychange'));
    const before = stateCalls();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBeGreaterThan(before);

    s.drop(4000);
    const after = stateCalls();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(after);
  });
});
