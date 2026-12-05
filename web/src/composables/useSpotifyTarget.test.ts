import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import type { Device, Session, SpotifyDevice, SpotifyState } from '@/api/types';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import { useSpotifyTarget } from './useSpotifyTarget';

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

const player = (id: string, name: string) => ({ id, name, online: true }) as unknown as Device;
const album = 'spotify:album:0000000000000000000001';
const trackUri = 'spotify:track:0000000000000000000001';

let fetchMock: ReturnType<typeof vi.fn>;
let playStatus = 204;
let current: SpotifyState;

beforeEach(() => {
  localStorage.clear();
  setActivePinia(createPinia());
  connected.value = true;
  playStatus = 204;
  // The desktop app: its loopback proxy adds this tag, and the Spotify calls need it.
  const meta = document.createElement('meta');
  meta.name = 'musicd-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
  fetchMock = vi.fn((url: string) => {
    if (url.includes('/player/play') && playStatus !== 204)
      return Promise.resolve(new Response('Spotify said no', { status: playStatus }));
    if (url.startsWith('/desktop/spotify/state'))
      return Promise.resolve(new Response(JSON.stringify(current), { status: 200 }));
    return Promise.resolve(new Response(null, { status: 204 }));
  });
  vi.stubGlobal('fetch', fetchMock);
});

afterEach(() => {
  connected.value = false;
  vi.unstubAllGlobals();
  document.head.querySelectorAll('meta[name="musicd-desktop-player"]').forEach((m) => m.remove());
});

function setup(devices: SpotifyDevice[] | null, players: Device[] = [], activeId?: string) {
  const spotify = useSpotifyStore();
  current = state(devices);
  spotify.state = current;
  const ds = useDevicesStore();
  ds.setAll(players);
  if (activeId) ds.select(activeId);
  return { spotify, ds, t: useSpotifyTarget() };
}

describe('useSpotifyTarget', () => {
  it('starts on the Soloist when no device was picked', () => {
    const { t } = setup([dev('a', 'Kitchen'), dev('s', 'Test Mac', { soloist: true })]);
    expect(t.target.value?.id).toBe('s');
    expect(t.hint.value).toBe('');
  });

  it("ignores musicd's selected player", () => {
    const { t } = setup(
      [dev('s', 'Test Mac', { soloist: true }), dev('a', 'Living Room')],
      [player('upnp:1', 'Living Room')],
      'upnp:1',
    );
    expect(t.target.value?.id).toBe('s');
  });

  it('starts on the picked device while it is listed, else on the Soloist', () => {
    const { t, spotify } = setup([dev('a', 'Kitchen'), dev('s', 'Test Mac', { soloist: true })]);
    spotify.setStart('a');
    expect(t.target.value?.id).toBe('a');
    spotify.state = state([dev('s', 'Test Mac', { soloist: true })]);
    expect(t.target.value?.id).toBe('s');
  });

  it('never starts on a restricted device', () => {
    const { t, spotify } = setup([
      dev('a', 'TV', { restricted: true }),
      dev('s', 'Test Mac', { soloist: true }),
    ]);
    spotify.setStart('a');
    expect(t.target.value?.id).toBe('s');
  });

  it('has no target when nothing it may start on is listed', () => {
    const { t } = setup([dev('a', 'Kitchen')]);
    expect(t.target.value).toBeNull();
    expect(t.hint.value).toBe('Pick a Spotify speaker in Devices');
  });

  it('gives no hint while the device list loads', () => {
    const { t } = setup(null);
    expect(t.target.value).toBeNull();
    expect(t.hint.value).toBe('');
  });

  it('plays on the target, pauses musicd and selects Spotify', async () => {
    const { t, ds } = setup([dev('s', 'Test Mac', { soloist: true })]);
    usePlayerStore().set({
      deviceId: ds.activeId,
      state: 'playing',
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
      rev: 1,
    } as unknown as Session);
    const source = useSourceStore();
    const select = vi.spyOn(source, 'select');
    expect(source.musicdPlaying).toBe(true);
    expect(await t.play(album, trackUri)).toBe(true);
    const posts = fetchMock.mock.calls.filter(([, init]) => init?.method === 'POST');
    expect(posts.map(([u]) => u)).toEqual([
      '/desktop/spotify/player/play',
      expect.stringContaining('/pause'),
    ]);
    expect(JSON.parse(posts[0][1].body)).toEqual({
      contextUri: album,
      offsetUri: trackUri,
      deviceId: 's',
    });
    expect(source.kind).toBe('musicd');
    expect(select).toHaveBeenCalledWith('spotify');
  });

  it('changes nothing else when the play fails', async () => {
    playStatus = 502;
    const { t } = setup([dev('s', 'Test Mac', { soloist: true })]);
    const source = useSourceStore();
    const select = vi.spyOn(source, 'select');
    expect(await t.play(album, trackUri)).toBe(false);
    expect(select).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.filter(([, init]) => init?.method === 'POST')).toHaveLength(1);
    expect(useToastsStore().toasts.map((x) => x.message)).toContain('Spotify said no');
  });

  it('does nothing without a target', async () => {
    const { t } = setup([dev('a', 'Kitchen')]);
    expect(await t.play(album, trackUri)).toBe(false);
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
