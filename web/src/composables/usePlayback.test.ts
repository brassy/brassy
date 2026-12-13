import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type { Session, SpotifyState } from '@/api/types';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import { usePlayback } from './usePlayback';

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
        coverUrl: 'https://example.com/cover.jpg',
        durationMs: 200_000,
        url: 'https://open.spotify.com/track/0000000000000000000001',
      },
      positionMs: 10_000,
      shuffle: true,
      repeat: 'context',
      ...patch,
    },
    devices: [],
  };
}

let rev = 0;
function session(state: string, patch: Partial<Session> = {}): Session {
  return {
    deviceId: useDevicesStore().activeId,
    state,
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
    track: { title: 'Local', artist: 'Someone', codec: 'flac', lossless: true },
    rev: ++rev,
    ...patch,
  } as never;
}

let fetchMock: ReturnType<typeof vi.fn>;

beforeEach(() => {
  // The devices store keeps the selected player there.
  localStorage.clear();
  setActivePinia(createPinia());
  connected.value = true;
  fetchMock = vi.fn(() => Promise.resolve(new Response(null, { status: 204 })));
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  connected.value = false;
  vi.unstubAllGlobals();
});

const urls = () => fetchMock.mock.calls.map(([url]) => url as string);
const source = { type: 'album', id: 1 } as never;

function playingSpotify(patch: Parameters<typeof spotifyState>[0] = {}) {
  const spotify = useSpotifyStore();
  spotify.state = spotifyState(patch);
  return vi.spyOn(spotify, 'pause').mockResolvedValue();
}

describe('usePlayback pausing Spotify', () => {
  it('pauses a playing Spotify when enqueue replaces and plays', async () => {
    const pause = playingSpotify();
    await usePlayback().enqueue(source, 'replace');
    expect(pause).toHaveBeenCalledOnce();
    expect(urls().at(-1)).toMatch(/\/queue$/);
  });

  it("doesn't pause Spotify when enqueue only appends", async () => {
    const pause = playingSpotify();
    await usePlayback().enqueue(source, 'append');
    await usePlayback().enqueue(source, 'next');
    expect(pause).not.toHaveBeenCalled();
  });

  it('pauses Spotify when playIndex starts a track', async () => {
    const pause = playingSpotify();
    await usePlayback().playIndex(2);
    expect(pause).toHaveBeenCalledOnce();
  });

  it('pauses Spotify when a move starts Brassy on another player, and shows Brassy', async () => {
    const pause = playingSpotify();
    const devices = useDevicesStore();
    devices.setAll([
      { id: 'slimproto:wiim', name: 'WiiM', driver: 'slimproto', online: true, settings: {} },
    ] as never);
    usePlayerStore().set(session('paused'));
    expect(useSourceStore().kind).toBe('spotify');
    await usePlayback().transferTo('slimproto:wiim');
    expect(pause).toHaveBeenCalledOnce();
    expect(urls().at(-1)).toMatch(/\/transfer$/);
    expect(devices.activeId).toBe('slimproto:wiim');
    expect(useSourceStore().kind).toBe('brassy');
  });

  it('leaves Spotify playing and the bar on it when a move fails', async () => {
    const pause = playingSpotify();
    useDevicesStore().setAll([
      { id: 'slimproto:wiim', name: 'WiiM', driver: 'slimproto', online: true, settings: {} },
    ] as never);
    usePlayerStore().set(session('paused'));
    expect(useSourceStore().kind).toBe('spotify');
    fetchMock.mockImplementation(() =>
      Promise.resolve(
        new Response(JSON.stringify({ error: { code: 'offline', message: 'offline' } }), {
          status: 409,
        }),
      ),
    );
    await usePlayback().transferTo('slimproto:wiim');
    expect(pause).not.toHaveBeenCalled();
    expect(useSourceStore().kind).toBe('spotify');
    expect(useToastsStore().toasts).toHaveLength(1);
  });

  it('pauses Spotify when toggle resumes Brassy, not when it pauses', async () => {
    const pause = playingSpotify();
    const player = usePlayerStore();
    player.set(session('paused'));
    await usePlayback().toggle();
    expect(pause).toHaveBeenCalledOnce();
    expect(urls().at(-1)).toMatch(/\/play$/);

    player.set(session('playing'));
    await usePlayback().toggle();
    expect(pause).toHaveBeenCalledOnce();
    expect(urls().at(-1)).toMatch(/\/pause$/);
  });

  it('leaves Spotify alone when it is paused, restricted or absent', async () => {
    const paused = playingSpotify({ playing: false });
    await usePlayback().playIndex(0);
    expect(paused).not.toHaveBeenCalled();

    const st = spotifyState();
    st.player!.device!.restricted = true;
    useSpotifyStore().state = st;
    await usePlayback().playIndex(0);
    expect(paused).not.toHaveBeenCalled();

    useSpotifyStore().state = null;
    await usePlayback().playIndex(0);
    expect(paused).not.toHaveBeenCalled();
  });

  it('toasts a failed Spotify pause and still starts Brassy', async () => {
    const pause = playingSpotify();
    pause.mockRejectedValue(new Error('No active device'));
    await usePlayback().playIndex(1);
    await Promise.resolve();
    expect(urls().at(-1)).toMatch(/\/play$/);
    expect(useToastsStore().toasts.map((t) => t.message)).toContain('No active device');
  });

  it('says which player Brassy starts on, as its owner named it, when it takes the bar from Spotify', async () => {
    playingSpotify();
    useDevicesStore().setAll([
      {
        id: 'slimproto:wiim',
        name: 'kitchen WiiM',
        driver: 'slimproto',
        online: true,
        settings: {},
      },
    ] as never);
    useDevicesStore().select('slimproto:wiim');
    expect(useSourceStore().kind).toBe('spotify');
    await usePlayback().enqueue(source, 'replace');
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Playing on kitchen WiiM']);
  });

  it('capitalises the local player in that toast', async () => {
    playingSpotify();
    await usePlayback().enqueue(source, 'replace');
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      `Playing on ${useDevicesStore().localLabel}`,
    ]);
  });

  it("doesn't say it when the bar already showed Brassy", async () => {
    await usePlayback().enqueue(source, 'replace');
    expect(useSourceStore().kind).toBe('brassy');
    expect(useToastsStore().toasts).toHaveLength(0);
  });

  it('gives only the error toast when the start fails', async () => {
    playingSpotify();
    fetchMock.mockImplementation(() =>
      Promise.resolve(
        new Response(JSON.stringify({ error: { code: 'offline', message: 'offline' } }), {
          status: 409,
        }),
      ),
    );
    await usePlayback().enqueue(source, 'replace');
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      'The selected player is offline.',
    ]);
  });

  it("doesn't say it for a move, which the user picked", async () => {
    playingSpotify();
    useDevicesStore().setAll([
      { id: 'slimproto:wiim', name: 'WiiM', driver: 'slimproto', online: true, settings: {} },
    ] as never);
    usePlayerStore().set(session('paused'));
    await usePlayback().transferTo('slimproto:wiim');
    expect(useSourceStore().kind).toBe('brassy');
    expect(useToastsStore().toasts).toHaveLength(0);
  });

  it('says it when toggle resumes or playIndex starts from Spotify', async () => {
    playingSpotify();
    usePlayerStore().set(session('paused'));
    await usePlayback().toggle();
    const messages = () => useToastsStore().toasts.map((t) => t.message);
    expect(messages()).toHaveLength(1);
    expect(messages()[0]).toMatch(/^Playing on /);

    useSourceStore().select('spotify');
    await usePlayback().playIndex(1);
    expect(messages()).toHaveLength(2);
  });

  it('has a pause for the selected player', async () => {
    await usePlayback().pause();
    expect(urls().at(-1)).toMatch(/\/pause$/);
  });
});
