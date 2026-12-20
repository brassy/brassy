import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState } from '@/api/types';
import { contextType, mergeTracks, spotifyUrl, useSpotifyStore } from './spotify';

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
    soloist: {
      mode: 'off',
      state: 'off',
      deviceName: 'Test Mac',
      remote: false,
      snapshot: null,
    },
    account,
    player: {
      device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume: 40, restricted: false },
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
  meta.name = 'brassy-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
}

const unwatchers: (() => void)[] = [];
function watch(s: ReturnType<typeof useSpotifyStore>, mode: 'page' | 'background' = 'page') {
  const u = s.watch(mode);
  unwatchers.push(u);
  return u;
}

function setVisibility(v: DocumentVisibilityState) {
  visibility = v;
  document.dispatchEvent(new Event('visibilitychange'));
}

const stateCalls = () =>
  fetchMock.mock.calls.filter(([url]) => url.startsWith('/desktop/spotify/state')).length;
const stateUrls = () =>
  fetchMock.mock.calls.map(([url]) => url).filter((u) => u.startsWith('/desktop/spotify/state'));
const posts = () =>
  fetchMock.mock.calls
    .filter(([, init]) => init?.method === 'POST')
    .map(([url, init]) => [url, JSON.parse(init.body)]);

beforeEach(() => {
  localStorage.clear();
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
  unwatchers.splice(0).forEach((u) => u());
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove());
});

describe('spotify store polling', () => {
  it('never polls outside the desktop app', async () => {
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(fetchMock).not.toHaveBeenCalled();
    expect(s.state).toBeNull();
  });

  it('polls every second only while the window is visible, until stopped', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(3_000);
    expect(stateCalls()).toBe(4); // at once, then each second
    expect(s.state?.account.user).toBe('Listener');

    setVisibility('hidden');
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(4);

    setVisibility('visible');
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateCalls()).toBe(6);

    unwatchers.splice(0).forEach((u) => u());
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(6);
  });

  it('asks for the background mode when only the player bar watches', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s, 'background');
    await vi.advanceTimersByTimeAsync(1_000);
    expect(new Set(stateUrls())).toEqual(new Set(['/desktop/spotify/state?mode=background']));
  });

  it('asks for the page mode while a page watches, then goes back', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s, 'background');
    await vi.advanceTimersByTimeAsync(0);
    const page = watch(s, 'page');
    await vi.advanceTimersByTimeAsync(0);
    expect(stateUrls().at(-1)).toBe('/desktop/spotify/state'); // at once, not a second later
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateUrls().at(-1)).toBe('/desktop/spotify/state');

    page();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateUrls().at(-1)).toBe('/desktop/spotify/state?mode=background');
  });

  it('asks for the background mode while the window is hidden, whatever page is open', async () => {
    inApp();
    const s = useSpotifyStore();
    unwatchers.push(s.watch('background', { hidden: true }));
    watch(s, 'page');
    await vi.advanceTimersByTimeAsync(0);
    setVisibility('hidden');
    await vi.advanceTimersByTimeAsync(3_000);
    expect(stateUrls().slice(-3)).toEqual(Array(3).fill('/desktop/spotify/state?mode=background'));

    setVisibility('visible');
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateUrls().at(-1)).toBe('/desktop/spotify/state');
  });

  it('polls for the page at once when it arrives during a background poll', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s, 'background'); // its first poll is out
    watch(s, 'page');
    await vi.advanceTimersByTimeAsync(0);
    expect(stateUrls()).toEqual([
      '/desktop/spotify/state?mode=background',
      '/desktop/spotify/state',
    ]);
  });

  it('keeps polling a hidden window only for a watcher that asks to', async () => {
    inApp();
    const s = useSpotifyStore();
    const plain = watch(s, 'background');
    await vi.advanceTimersByTimeAsync(0);
    setVisibility('hidden');
    const before = stateCalls();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(before);

    const kept = s.watch('background', { hidden: true });
    unwatchers.push(kept);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBeGreaterThan(before);

    kept();
    const after = stateCalls();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(after);
    plain();
  });

  it('polls until every watcher has gone, and an unwatch counts once', async () => {
    inApp();
    const s = useSpotifyStore();
    const a = watch(s, 'background');
    const b = watch(s, 'page');
    await vi.advanceTimersByTimeAsync(1_000);
    a();
    a();
    const before = stateCalls();
    await vi.advanceTimersByTimeAsync(2_000);
    expect(stateCalls()).toBeGreaterThan(before);

    b();
    const after = stateCalls();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(stateCalls()).toBe(after);
  });

  it('keeps the last state and reports a failed poll', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    fetchMock.mockImplementation(() =>
      Promise.resolve(new Response('Spotify service is down', { status: 502 })),
    );
    await vi.advanceTimersByTimeAsync(1_000);
    expect(s.error).toBe('Spotify service is down');
    expect(s.state?.account.user).toBe('Listener');
  });
});

describe('spotify store commands', () => {
  it('polls every tick for a moment after a command', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    await s.next();
    const after = stateCalls();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateCalls() - after).toBe(4);
    await vi.advanceTimersByTimeAsync(5_000);
    const later = stateCalls();
    await vi.advanceTimersByTimeAsync(1_000);
    expect(stateCalls() - later).toBe(1);
  });

  const twoDevices = (): SpotifyState =>
    state({
      devices: [
        {
          id: 'dev-1',
          name: 'Living room',
          type: 'Speaker',
          active: true,
          volume: 40,
          restricted: false,
          soloist: false,
        },
        {
          id: 'dev-2',
          name: 'Kitchen',
          type: 'Speaker',
          active: false,
          volume: 25,
          restricted: false,
          soloist: false,
        },
      ],
    });

  it('takes the device type from a pending transfer, then from the playback', async () => {
    inApp();
    current = twoDevices();
    current.devices![1]!.type = 'AVR';
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Living room', deviceType: 'Speaker' });
    await s.transfer('dev-2');
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Kitchen', deviceType: 'AVR' });
  });

  it('shows a transfer at once, until the playback reports it', async () => {
    inApp();
    current = twoDevices();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    const done = s.transfer('dev-2');
    // Before the app answers.
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Kitchen', volume: 25 });
    expect(s.devices.map((d) => d.active)).toEqual([false, true]);
    await done;
    // The Web API still reports the old device.
    await vi.advanceTimersByTimeAsync(1_000);
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Kitchen' });

    const moved = twoDevices();
    moved.player!.device = {
      id: 'dev-2',
      name: 'Kitchen',
      type: 'Speaker',
      volume: 30,
      restricted: false,
    };
    current = moved;
    await vi.advanceTimersByTimeAsync(250);
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Kitchen', volume: 30 });
    // Confirmed: what the app reports shows again.
    current = twoDevices();
    await vi.advanceTimersByTimeAsync(250);
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Living room' });
  });

  it('marks the device the playback is on, over the device list', async () => {
    inApp();
    const moved = twoDevices();
    moved.player!.device = {
      id: 'dev-2',
      name: 'Kitchen',
      type: 'Speaker',
      volume: 30,
      restricted: false,
    };
    current = moved;
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.devices.map((d) => d.active)).toEqual([false, true]);
  });

  it('starts on the Soloist unless another device was picked, never on a restricted one', async () => {
    inApp();
    current = twoDevices();
    current.devices = [
      ...current.devices!,
      {
        id: 'dev-mac',
        name: 'Test Mac',
        type: 'Computer',
        active: false,
        volume: 50,
        restricted: false,
        soloist: true,
      },
      {
        id: 'dev-tv',
        name: 'TV',
        type: 'TV',
        active: false,
        volume: null,
        restricted: true,
        soloist: false,
      },
    ];
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    // The account plays on Living room, but the start device stays the Soloist.
    expect(s.startDevice?.id).toBe('dev-mac');
    s.setStart('dev-2');
    expect(s.startDevice?.id).toBe('dev-2');
    s.setStart('dev-tv');
    expect(s.startDevice?.id).toBe('dev-mac');
    // Picking a start device is not remembered; only the unmute level is kept.
    expect(Object.keys(localStorage)).toEqual(['brassy.spotify.unmuteVolume']);
  });

  it('shows the playback where it was when a transfer fails, or is never confirmed', async () => {
    inApp();
    current = twoDevices();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    const ok = fetchMock.getMockImplementation() as (
      url: string,
      init?: RequestInit,
    ) => Promise<Response>;
    fetchMock.mockImplementation((url: string, init?: RequestInit) =>
      url === '/desktop/spotify/transfer'
        ? Promise.resolve(new Response('Device not found', { status: 409 }))
        : ok(url, init),
    );
    await expect(s.transfer('dev-2')).rejects.toThrow();
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Living room' });
    expect(s.devices.map((d) => d.active)).toEqual([true, false]);

    fetchMock.mockImplementation(ok);
    await s.transfer('dev-2');
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Kitchen' });
    await vi.advanceTimersByTimeAsync(11_000);
    expect(s.nowPlaying).toMatchObject({ deviceName: 'Living room' });
  });

  it('stops following the Soloist at once when moving away from it', async () => {
    inApp();
    const solo = soloistState();
    const p = state().player!;
    current = {
      ...solo,
      account,
      player: { ...p, device: { ...p.device!, name: 'Test Mac' } },
      devices: [
        {
          id: 'dev-s',
          name: 'Test Mac',
          type: 'Computer',
          active: true,
          volume: 70,
          restricted: false,
          soloist: true,
        },
        {
          id: 'dev-2',
          name: 'Kitchen',
          type: 'Speaker',
          active: false,
          volume: 25,
          restricted: false,
          soloist: false,
        },
      ],
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toMatchObject({ source: 'soloist' });
    await s.transfer('dev-2');
    expect(s.nowPlaying).toMatchObject({ source: 'account', deviceName: 'Kitchen' });
  });
});

describe('spotify store progress', () => {
  it('counts on between polls while playing, from the first of repeated readings', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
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
    watch(s);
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
    watch(s);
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
    watch(s);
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

  it("follows the Soloist's snapshot while the account plays on it, and controls Soloist", async () => {
    inApp();
    const p = state().player!;
    current = {
      ...soloistState(),
      account,
      player: { ...p, device: { ...p.device!, name: 'Test Mac' } },
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toMatchObject({ source: 'soloist', track: { name: 'Square' } });
    await s.next();
    // Right after a transfer the Web API may not report the playback yet.
    current = { ...soloistState(), account, player: null };
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.nowPlaying).toMatchObject({ source: 'soloist', track: { name: 'Square' } });
    expect(posts()).toEqual([['/desktop/spotify/soloist', { command: 'skip_next' }]]);
  });

  it("shows the account's position while a restarted Soloist reports 0 for the paused track", async () => {
    inApp();
    const solo = soloistState();
    const snap = { ...solo.soloist.snapshot!, playing: false, positionMs: 0 };
    const p = state().player!;
    current = {
      ...solo,
      account,
      soloist: { ...solo.soloist, snapshot: snap },
      player: {
        ...p,
        playing: false,
        device: { ...p.device!, name: 'Test Mac' },
        track: { ...p.track!, uri: snap.track!.uri },
        positionMs: 42_000,
      },
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toMatchObject({ source: 'soloist', positionMs: 42_000 });
    expect(s.positionMs).toBe(42_000);

    // Right after a transfer the Web API may report no playback, or 0, for a moment.
    const before = current;
    current = { ...before, player: null };
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.positionMs).toBe(42_000);
    current = { ...before, player: { ...before.player!, positionMs: 0 } };
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.positionMs).toBe(42_000);

    // Once the Soloist reports a position of its own, its 0 is a real one again.
    const withSnap = (positionMs: number): SpotifyState => ({
      ...before,
      player: { ...before.player!, positionMs: 0 },
      soloist: { ...before.soloist, snapshot: { ...snap, positionMs } },
    });
    current = withSnap(50_000);
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.positionMs).toBe(50_000);
    current = withSnap(0);
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.positionMs).toBe(0);

    // Another track on the account says nothing about the Soloist's.
    current = {
      ...before,
      player: {
        ...before.player!,
        track: { ...p.track!, uri: 'spotify:track:0000000000000000000009' },
      },
    };
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.positionMs).toBe(0);
  });

  it('takes the context from the playback it follows, and plays a track in it via the account', async () => {
    inApp();
    const album = 'spotify:album:0000000000000000000001';
    const liked = 'spotify:user:listener:collection';
    const solo = soloistState();
    const p = state().player!;
    current = {
      ...solo,
      account,
      player: { ...p, context: { uri: album, type: 'album' } },
      soloist: {
        ...solo.soloist,
        snapshot: {
          ...solo.soloist.snapshot!,
          context: { uri: liked, name: 'Liked Songs', coverUrl: 'https://i.scdn.co/image/x' },
        },
      },
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying?.context).toEqual({ uri: album, type: 'album', name: '', coverUrl: '' });

    // While the account plays on the Soloist, the page follows the Soloist's context.
    current = {
      ...current,
      player: { ...current.player!, device: { ...p.device!, name: 'Test Mac' } },
    };
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.followSoloist).toBe(true);
    expect(s.nowPlaying?.context).toEqual({
      uri: liked,
      type: 'collection',
      name: 'Liked Songs',
      coverUrl: 'https://i.scdn.co/image/x',
    });

    await s.playInContext(album, 'spotify:track:0000000000000000000003');
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        { contextUri: album, offsetUri: 'spotify:track:0000000000000000000003' },
      ],
    ]);
  });

  it('sends the device to play on', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    fetchMock.mockClear();
    await s.playInContext(
      'spotify:album:0000000000000000000001',
      'spotify:track:0000000000000000000003',
      'dev-9',
    );
    expect(posts()).toEqual([
      [
        '/desktop/spotify/player/play',
        {
          contextUri: 'spotify:album:0000000000000000000001',
          offsetUri: 'spotify:track:0000000000000000000003',
          deviceId: 'dev-9',
        },
      ],
    ]);
  });

  it('has no context when the playback reports none', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying?.context).toBeNull();
  });

  it("takes an artist's popular-tracks list from the Soloist when the account reports no context", async () => {
    inApp();
    const solo = soloistState();
    const p = state().player!;
    const snap = solo.soloist.snapshot!;
    current = {
      ...solo,
      account,
      player: { ...p, track: { ...p.track!, uri: snap.track!.uri } },
      soloist: {
        ...solo.soloist,
        snapshot: {
          ...snap,
          active: false,
          context: {
            uri: 'spotify:list:popular-release-segments-main-roles:artist_0000000000000000000007',
            name: '',
            coverUrl: '',
          },
        },
      },
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.followSoloist).toBe(false);
    expect(s.nowPlaying?.context).toMatchObject({
      uri: 'spotify:artist:0000000000000000000007',
      type: 'artist',
    });
  });

  it("keeps the Soloist's context while the account still reports the previous track", async () => {
    inApp();
    const solo = soloistState();
    const p = state().player!;
    const snap = solo.soloist.snapshot!;
    current = {
      ...solo,
      account,
      player: { ...p, track: { ...p.track!, uri: 'spotify:track:0000000000000000000009' } },
      soloist: {
        ...solo.soloist,
        snapshot: {
          ...snap,
          active: true,
          deviceName: 'Another name',
          context: { uri: 'spotify:list:x:artist_0000000000000000000007', name: '', coverUrl: '' },
        },
      },
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying?.context).toMatchObject({ uri: 'spotify:artist:0000000000000000000007' });
  });

  it("keeps the Soloist's context while the account is a track ahead of or behind it", async () => {
    inApp();
    const solo = soloistState();
    const p = state().player!;
    const snap = solo.soloist.snapshot!;
    const ahead = { ...snap.track!, uri: 'spotify:track:0000000000000000000008' };
    const behind = { ...snap.track!, uri: 'spotify:track:0000000000000000000009' };
    const soloist = {
      ...solo.soloist,
      snapshot: {
        ...snap,
        active: false,
        upcoming: [ahead],
        previous: [behind],
        context: { uri: 'spotify:list:x:artist_0000000000000000000007', name: '', coverUrl: '' },
      },
    };
    const s = useSpotifyStore();
    watch(s);
    for (const track of [ahead, behind]) {
      current = {
        ...solo,
        account,
        player: { ...p, track: { ...p.track!, uri: track.uri } },
        soloist,
      };
      await vi.advanceTimersByTimeAsync(1000);
      expect(s.nowPlaying?.context).toMatchObject({ uri: 'spotify:artist:0000000000000000000007' });
    }
    // Another track says nothing about the Soloist's playback.
    current = {
      ...solo,
      account,
      player: { ...p, track: { ...p.track!, uri: 'spotify:track:0000000000000000000005' } },
      soloist,
    };
    await vi.advanceTimersByTimeAsync(1000);
    expect(s.nowPlaying?.context).toBeNull();
  });

  it("follows the Soloist's paused track while the account plays nothing, and controls Soloist", async () => {
    inApp();
    const solo = soloistState();
    const snapshot = { ...solo.soloist.snapshot!, active: false, playing: false };
    current = { ...solo, account, player: null, soloist: { ...solo.soloist, snapshot } };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.accountIdle).toBe(true);
    expect(s.followSoloist).toBe(true);
    expect(s.nowPlaying).toMatchObject({ source: 'soloist', playing: false });
    expect(s.nowPlaying?.track?.name).toBe('Square');
    fetchMock.mockClear();
    await s.play();
    expect(posts()).toEqual([['/desktop/spotify/soloist', { command: 'play' }]]);
  });

  describe('a paused Soloist track moved to another device', () => {
    const kitchen = {
      id: 'dev-2',
      name: 'Kitchen',
      type: 'Speaker',
      active: false,
      volume: 30,
      restricted: false,
      soloist: false,
    };
    const mac = { ...kitchen, id: 'dev-mac', name: 'Test Mac', type: 'Computer', soloist: true };
    const held = async (
      source: { source?: string } = {},
      context = true,
      uri?: string,
      ctxUri = 'spotify:album:0000000000000000000009',
    ) => {
      inApp();
      const solo = soloistState();
      const snapshot = {
        ...solo.soloist.snapshot!,
        active: false,
        playing: false,
        positionMs: 61_000,
        context: context ? { uri: ctxUri, name: '', coverUrl: '' } : null,
      };
      snapshot.track = { ...snapshot.track!, source: 'context', ...source };
      if (uri) snapshot.track.uri = uri;
      current = {
        ...solo,
        account,
        player: null,
        devices: [mac, kitchen],
        soloist: { ...solo.soloist, snapshot },
      };
      const s = useSpotifyStore();
      watch(s);
      await vi.advanceTimersByTimeAsync(0);
      s.setStart('dev-2');
      fetchMock.mockClear();
      return s;
    };

    it('shows the track paused on the picked device, and Play resumes it there', async () => {
      const s = await held();
      expect(s.held).toBe(true);
      expect(s.nowPlaying).toMatchObject({
        source: 'account',
        deviceName: 'Kitchen',
        playing: false,
        volume: null,
        format: null,
      });
      expect(s.upcoming).toEqual([]);
      await s.play();
      expect(posts()).toEqual([
        [
          '/desktop/spotify/player/play',
          {
            contextUri: 'spotify:album:0000000000000000000009',
            offsetUri: 'spotify:track:0000000000000000000002',
            positionMs: 61_000,
            deviceId: 'dev-2',
          },
        ],
      ]);
    });

    it('seeks only the resume position before it plays', async () => {
      const s = await held();
      await s.seek(90_000);
      expect(posts()).toEqual([]);
      expect(s.positionMs).toBe(90_000);
      await s.play();
      expect(posts()[0]![1]).toMatchObject({ positionMs: 90_000 });
    });

    it('drops the seek position when another device is picked', async () => {
      const s = await held();
      await s.seek(90_000);
      s.setStart('');
      await vi.advanceTimersByTimeAsync(1000);
      expect(s.positionMs).toBe(61_000);
      s.setStart('dev-2');
      await vi.advanceTimersByTimeAsync(0);
      expect(s.positionMs).toBe(61_000);
      fetchMock.mockClear();
      await s.play();
      expect(posts()[0]![1]).toMatchObject({ positionMs: 61_000 });
    });

    it.each([
      ['it has no context', {}, false],
      ['it came from the queue', { source: 'queue' }, true],
    ])('plays the track alone when %s', async (_why, source, context) => {
      const s = await held(source, context);
      await s.play();
      expect(posts()[0]![1]).toEqual({
        trackUri: 'spotify:track:0000000000000000000002',
        positionMs: 61_000,
        deviceId: 'dev-2',
      });
    });

    it("resumes from the account's last position while the Soloist reports 0", async () => {
      const s = await held();
      s.setStart('');
      const snap = { ...current.soloist.snapshot!, positionMs: 0 };
      const p = state().player!;
      const track = { ...p.track!, uri: snap.track!.uri };
      // The account last played the track on the Soloist, then let go of it.
      current = {
        ...current,
        soloist: { ...current.soloist, snapshot: snap },
        player: { ...p, playing: false, track, positionMs: 42_000 },
      };
      await vi.advanceTimersByTimeAsync(1000);
      current = { ...current, player: null };
      await vi.advanceTimersByTimeAsync(1000);
      s.setStart('dev-2');
      expect(s.held).toBe(true);
      expect(s.positionMs).toBe(42_000);
      fetchMock.mockClear();
      await s.play();
      expect(posts()[0]![1]).toMatchObject({ positionMs: 42_000, deviceId: 'dev-2' });
    });

    it.each([
      ['playlist', 'spotify:playlist:0000000000000000000008'],
      ['show', 'spotify:show:0000000000000000000004'],
    ])('plays an episode inside its %s', async (_kind, ctxUri) => {
      const episode = 'spotify:episode:0000000000000000000003';
      const s = await held({}, true, episode, ctxUri);
      expect(s.canResume).toBe(true);
      await s.play();
      expect(posts()[0]![1]).toEqual({
        contextUri: ctxUri,
        offsetUri: episode,
        positionMs: 61_000,
        deviceId: 'dev-2',
      });
    });

    it.each([
      ['alone', {}, false],
      ['from the queue', { source: 'queue' }, true],
    ])("can't resume an episode %s, and sends nothing", async (_where, source, context) => {
      const show = 'spotify:show:0000000000000000000004';
      const s = await held(source, context, 'spotify:episode:0000000000000000000003', show);
      expect(s.held).toBe(true);
      expect(s.canResume).toBe(false);
      await expect(s.play()).rejects.toThrow("can't be resumed on Kitchen");
      expect(posts()).toEqual([]);
    });

    it('sends no other control to the Soloist', async () => {
      const s = await held();
      await Promise.all([
        s.next(),
        s.previous(),
        s.setVolume(10),
        s.toggleMute(),
        s.setShuffle(true),
        s.setRepeat('context'),
      ]);
      expect(posts()).toEqual([]);
    });

    it('is not held on the Soloist, or once the picked device leaves the list', async () => {
      const s = await held();
      s.setStart('dev-mac');
      expect(s.held).toBe(false);
      expect(s.nowPlaying?.source).toBe('soloist');
      s.setStart('dev-gone');
      expect(s.held).toBe(false);
    });

    it('clears the pick once the account plays the track', async () => {
      const s = await held();
      current = { ...state(), devices: [mac, kitchen], soloist: current.soloist };
      await s.play();
      await vi.advanceTimersByTimeAsync(1000);
      expect(s.held).toBe(false);
      expect(s.startDevice?.id).toBe('dev-mac');
    });
  });

  describe("the account's paused track moved to another device", () => {
    const kitchen = {
      id: 'dev-2',
      name: 'Kitchen',
      type: 'Speaker',
      active: false,
      volume: 30,
      restricted: false,
      soloist: false,
    };
    const living = { ...kitchen, id: 'dev-1', name: 'Living room', volume: 40 };
    const held = async (context: { uri: string; type: string } | null = null) => {
      inApp();
      const p = state().player!;
      current = state({
        player: { ...p, playing: false, positionMs: 61_000, context },
        devices: [living, kitchen],
      });
      const s = useSpotifyStore();
      watch(s);
      await vi.advanceTimersByTimeAsync(0);
      expect(s.holdOn('dev-2')).toBe(true);
      fetchMock.mockClear();
      return s;
    };

    it('shows the track paused on the picked device, and Play resumes it there', async () => {
      const s = await held({ uri: 'spotify:album:0000000000000000000009', type: 'album' });
      expect(s.held).toBe(true);
      expect(s.nowPlaying).toMatchObject({
        source: 'account',
        deviceName: 'Kitchen',
        playing: false,
        volume: null,
      });
      expect(s.devices.find((d) => d.active)?.id).toBe('dev-2');
      await s.play();
      expect(posts()).toEqual([
        [
          '/desktop/spotify/player/play',
          {
            contextUri: 'spotify:album:0000000000000000000009',
            offsetUri: 'spotify:track:0000000000000000000001',
            positionMs: 61_000,
            deviceId: 'dev-2',
          },
        ],
      ]);
    });

    it('plays the track alone outside an album, playlist or show, from a seek', async () => {
      const s = await held({ uri: 'spotify:user:x:collection', type: 'collection' });
      await s.seek(90_000);
      expect(posts()).toEqual([]);
      await s.play();
      expect(posts()[0]![1]).toEqual({
        trackUri: 'spotify:track:0000000000000000000001',
        positionMs: 90_000,
        deviceId: 'dev-2',
      });
    });

    it('sends no other control to the device that paused', async () => {
      const s = await held();
      await Promise.all([s.next(), s.previous(), s.setVolume(10), s.setShuffle(true)]);
      expect(posts()).toEqual([]);
    });

    it('drops the hold when its own device is picked, or the account plays', async () => {
      const s = await held();
      s.holdOn('dev-1');
      expect(s.held).toBe(false);
      s.holdOn('dev-2');
      current = { ...current, player: { ...current.player!, playing: true } };
      await vi.advanceTimersByTimeAsync(1000);
      expect(s.held).toBe(false);
      current = { ...current, player: { ...current.player!, playing: false } };
      await vi.advanceTimersByTimeAsync(1000);
      expect(s.held).toBe(false);
    });

    it('holds nothing while the account plays', async () => {
      inApp();
      current = state({ devices: [living, kitchen] });
      const s = useSpotifyStore();
      watch(s);
      await vi.advanceTimersByTimeAsync(0);
      expect(s.holdOn('dev-2')).toBe(false);
      expect(s.held).toBe(false);
    });
  });

  it('shows nothing playing when neither the account nor the Soloist has a track', async () => {
    inApp();
    const solo = soloistState();
    const snapshot = { ...solo.soloist.snapshot!, active: false, track: null };
    current = { ...solo, account, player: null, soloist: { ...solo.soloist, snapshot } };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.nowPlaying).toBeNull();
  });

  it("shows the account's playback elsewhere over the Soloist's paused track", async () => {
    inApp();
    const solo = soloistState();
    const snapshot = { ...solo.soloist.snapshot!, active: false };
    current = { ...state(), soloist: { ...solo.soloist, snapshot } };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    expect(s.followSoloist).toBe(false);
    expect(s.nowPlaying).toMatchObject({ source: 'account', deviceName: 'Living room' });
  });

  it('plays in a context on the start device while the account plays nothing', async () => {
    inApp();
    current = {
      ...state(),
      player: null,
      devices: [
        {
          id: 'dev-mac',
          name: 'Test Mac',
          type: 'Computer',
          active: false,
          volume: 50,
          restricted: false,
          soloist: true,
        },
      ],
    };
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    fetchMock.mockClear();
    await s.playInContext(
      'spotify:album:0000000000000000000001',
      'spotify:track:0000000000000000000003',
    );
    expect(posts()[0]![1]).toMatchObject({ deviceId: 'dev-mac' });
  });

  describe('playTrack and playContext', () => {
    const trackUri = 'spotify:track:0000000000000000000003';
    const artistUri = 'spotify:artist:0000000000000000000007';
    const mac = {
      id: 'dev-mac',
      name: 'Test Mac',
      type: 'Computer',
      active: false,
      volume: 50,
      restricted: false,
      soloist: true,
    };

    async function store(st: SpotifyState) {
      inApp();
      current = st;
      const s = useSpotifyStore();
      watch(s);
      await vi.advanceTimersByTimeAsync(0);
      fetchMock.mockClear();
      return s;
    }

    it('play on the start device while the account plays nothing', async () => {
      const s = await store({ ...state(), player: null, devices: [mac] });
      await s.playTrack(trackUri);
      await s.playContext(artistUri);
      expect(posts()).toEqual([
        ['/desktop/spotify/player/play', { trackUri, deviceId: 'dev-mac' }],
        ['/desktop/spotify/player/play', { contextUri: artistUri, deviceId: 'dev-mac' }],
      ]);
    });

    it('play where the account plays, naming no device', async () => {
      const s = await store({ ...state(), devices: [mac] });
      await s.playTrack(trackUri);
      await s.playContext(artistUri);
      expect(posts()).toEqual([
        ['/desktop/spotify/player/play', { trackUri }],
        ['/desktop/spotify/player/play', { contextUri: artistUri }],
      ]);
    });

    it('play on the device asked for', async () => {
      const s = await store({ ...state(), player: null, devices: [mac] });
      await s.playTrack(trackUri, 'dev-9');
      await s.playContext(artistUri, 'dev-9');
      expect(posts()).toEqual([
        ['/desktop/spotify/player/play', { trackUri, deviceId: 'dev-9' }],
        ['/desktop/spotify/player/play', { contextUri: artistUri, deviceId: 'dev-9' }],
      ]);
    });
  });
});

describe('spotify store controls', () => {
  /** Holds each POST until release is called, so a command can be caught on its way. */
  function holdPosts() {
    const waiting: (() => void)[] = [];
    fetchMock.mockImplementation((_url: string, init?: RequestInit) =>
      init?.method === 'POST'
        ? new Promise<Response>((r) => waiting.push(() => r(new Response(null, { status: 204 }))))
        : Promise.resolve(new Response(JSON.stringify(current), { status: 200 })),
    );
    return async () => {
      waiting.shift()?.();
      await vi.advanceTimersByTimeAsync(0);
    };
  }
  const playing = (on: boolean) => {
    current = state({ player: { ...state().player!, playing: on } });
  };

  it('shows a pause at once and keeps it over readings from before it', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(1_000);
    const release = holdPosts();
    const done = s.pause();
    expect(s.nowPlaying?.playing).toBe(false);
    const at = s.positionMs;
    // The reading still says playing while the command is on its way, and just after.
    await vi.advanceTimersByTimeAsync(1_000);
    expect(s.nowPlaying?.playing).toBe(false);
    expect(s.positionMs).toBe(at);
    await release();
    await done;
    await vi.advanceTimersByTimeAsync(1_000);
    expect(s.nowPlaying?.playing).toBe(false);
    playing(false);
    await vi.advanceTimersByTimeAsync(300);
    expect(s.nowPlaying?.playing).toBe(false);
    // Confirmed: a later change elsewhere shows at once.
    playing(true);
    await vi.advanceTimersByTimeAsync(300);
    expect(s.nowPlaying?.playing).toBe(true);
  });

  it('shows the reading again when a command is never confirmed, or fails', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    await s.setShuffle(true);
    expect(s.nowPlaying?.shuffle).toBe(true);
    await vi.advanceTimersByTimeAsync(4_000);
    expect(s.nowPlaying?.shuffle).toBe(true);
    await vi.advanceTimersByTimeAsync(2_000);
    expect(s.nowPlaying?.shuffle).toBe(false);

    fetchMock.mockImplementation((_url: string, init?: RequestInit) =>
      Promise.resolve(
        init?.method === 'POST'
          ? new Response("Spotify didn't take the command", { status: 502 })
          : new Response(JSON.stringify(current), { status: 200 }),
      ),
    );
    await expect(s.setRepeat('track')).rejects.toThrow();
    expect(s.nowPlaying?.repeat).toBe('off');
    await expect(s.pause()).rejects.toThrow();
    expect(s.nowPlaying?.playing).toBe(true);
  });

  it('sends commands one at a time, the last of a kind replacing one that waits', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    const release = holdPosts();
    const sent = [s.setVolume(10), s.setVolume(20), s.setVolume(30), s.next()];
    expect(s.nowPlaying?.volume).toBe(30);
    for (let i = 0; i < 3; i++) await release();
    await Promise.all(sent);
    expect(posts()).toEqual([
      ['/desktop/spotify/player/volume', { volume: 10 }],
      ['/desktop/spotify/player/volume', { volume: 30 }],
      ['/desktop/spotify/player/next', {}],
    ]);
  });

  it('pauses once when pause is pressed again before a reading shows it', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    const release = holdPosts();
    // Pause, play and pause again while the first is on its way: the play gives way.
    const sent = [s.pause(), s.play(), s.pause()];
    expect(s.nowPlaying?.playing).toBe(false);
    await release();
    await release();
    await Promise.all(sent);
    expect(posts()).toEqual([['/desktop/spotify/player/pause', {}]]);
  });

  it('moves on from a command that never answers', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    const release = holdPosts();
    const stuck = s.pause().catch((e: Error) => e.message);
    const after = s.setShuffle(true);
    await vi.advanceTimersByTimeAsync(15_000);
    expect(await stuck).toBe("Spotify didn't answer");
    expect(s.nowPlaying?.playing).toBe(true);
    await release();
    await release();
    await after;
    expect(posts().map(([url]) => url)).toEqual([
      '/desktop/spotify/player/pause',
      '/desktop/spotify/player/shuffle',
    ]);
  });

  it('holds a seek against readings from before it', async () => {
    inApp();
    const s = useSpotifyStore();
    watch(s);
    await vi.advanceTimersByTimeAsync(0);
    await s.seek(100_000);
    await vi.advanceTimersByTimeAsync(500);
    expect(s.positionMs).toBe(100_500);
    current = state({ player: { ...state().player!, positionMs: 100_700 } });
    await vi.advanceTimersByTimeAsync(300);
    expect(s.positionMs).toBe(100_700);
  });
});

describe('mergeTracks', () => {
  const t = (n: number) => ({ uri: `t${n}` });
  const uris = (l: { uri: string }[]) => l.map((x) => x.uri).join(',');

  it('adds new tracks after the ones before them in the list', () => {
    const l = [t(3), t(4)];
    mergeTracks(l, [t(4), t(5), t(6)]);
    expect(uris(l)).toBe('t3,t4,t5,t6');
  });

  it('puts tracks that precede known ones before them', () => {
    const l = [t(3), t(4), t(5)];
    mergeTracks(l, [t(1), t(2), t(3), t(4)]);
    expect(uris(l)).toBe('t1,t2,t3,t4,t5');
  });

  it('appends a sequence that meets none of the known tracks', () => {
    const l = [t(3)];
    mergeTracks(l, [t(8), t(9)]);
    expect(uris(l)).toBe('t3,t8,t9');
  });
});

describe('contextType', () => {
  it('reads the type of a context URI, and collection for Liked Songs', () => {
    expect(contextType('spotify:album:0000000000000000000001')).toBe('album');
    expect(contextType('spotify:playlist:0000000000000000000001')).toBe('playlist');
    expect(contextType('spotify:user:listener:collection')).toBe('collection');
    expect(contextType('spotify:album:')).toBe('');
    expect(contextType('https://open.spotify.com/album/0000000000000000000001')).toBe('');
    expect(contextType('')).toBe('');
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
