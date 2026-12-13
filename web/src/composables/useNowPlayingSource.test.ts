import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { nextTick } from 'vue';
import type { Session, SoloistFormat, SpotifyState } from '@/api/types';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import { useNowPlayingSource } from './useNowPlayingSource';
import { usePlayback } from './usePlayback';

function spotifyState(
  patch: Partial<NonNullable<SpotifyState['player']>> = {},
  volume: number | null = 40,
): SpotifyState {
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
      device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume, restricted: false },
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

describe('useNowPlayingSource', () => {
  it('shows Brassy by default', () => {
    usePlayerStore().set(session('paused'));
    const src = useNowPlayingSource();
    expect(src.state.value.kind).toBe('brassy');
    expect(src.state.value.title).toBe('Local');
    expect(src.state.value.to).toEqual({ name: 'now-playing' });
    expect(src.state.value.canMute).toBe(true);
    expect(src.state.value.badge?.label).toBeTruthy();
  });

  it('follows Spotify when it starts playing, and keeps it while paused', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    player.set(session('paused'));
    spotify.state = spotifyState({ playing: false });
    const src = useNowPlayingSource();
    expect(src.state.value.kind).toBe('brassy');

    spotify.state = spotifyState();
    await nextTick();
    expect(src.state.value).toMatchObject({
      kind: 'spotify',
      title: 'Sine',
      subtitle: 'Test Artist, Guest · on Living room',
      coverUrl: 'https://example.com/cover.jpg',
      to: { name: 'spotify' },
      volume: 40,
      muted: false,
      canMute: true,
      badge: null,
    });

    spotify.state = spotifyState({}, 0);
    await nextTick();
    expect(src.state.value).toMatchObject({ volume: 0, muted: true, canMute: true });

    spotify.state = spotifyState({}, null);
    await nextTick();
    expect(src.state.value).toMatchObject({ volume: null, muted: false, canMute: false });

    spotify.state = spotifyState({ playing: false });
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');

    player.set(session('playing'));
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');
  });

  it('prefers Brassy when both play at load', () => {
    usePlayerStore().set(session('playing'));
    useSpotifyStore().state = spotifyState();
    expect(useNowPlayingSource().state.value.kind).toBe('brassy');
  });

  it('keeps Brassy when Spotify first reads playing after Brassy', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    const src = useNowPlayingSource();
    player.set(session('playing'));
    await nextTick();
    spotify.state = spotifyState();
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');

    spotify.state = spotifyState({ playing: false });
    await nextTick();
    spotify.state = spotifyState();
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');
  });

  it('takes Brassy when its first session plays after Spotify', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    const src = useNowPlayingSource();
    spotify.state = spotifyState();
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');
    player.set(session('playing'));
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');
  });

  it("doesn't count a detached Brassy session as playing", async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    spotify.state = spotifyState();
    const src = useNowPlayingSource();
    expect(src.state.value.kind).toBe('spotify');

    player.set(session('playing', { detached: true }));
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');
  });

  it('falls back to Brassy when Spotify has no track', async () => {
    const spotify = useSpotifyStore();
    spotify.state = spotifyState();
    const src = useNowPlayingSource();
    expect(src.state.value.kind).toBe('spotify');

    spotify.state = spotifyState({ track: null, playing: false });
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');

    // A track that comes back paused doesn't take the bar again.
    spotify.state = spotifyState({ playing: false });
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');
  });

  it('waits on a device that takes no commands', () => {
    const spotify = useSpotifyStore();
    const st = spotifyState();
    st.player!.device!.restricted = true;
    spotify.state = st;
    const m = useNowPlayingSource().state.value;
    expect(m).toMatchObject({ kind: 'spotify', disabled: true, canSeek: false });
    expect(m.subtitle).toBe("Test Artist, Guest · on Living room · can't be controlled from here");
  });

  it("shows the stream format a Soloist logged, and none for the account's devices", () => {
    const spotify = useSpotifyStore();
    const soloist = (format: SoloistFormat | null): SpotifyState => ({
      ...spotifyState(),
      account: { ...spotifyState().account, connected: false },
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
          track: { ...spotifyState().player!.track!, artists: ['Test Artist'] },
          positionMs: 0,
          volume: 50,
          shuffle: false,
          repeatContext: false,
          repeatTrack: false,
          format,
        },
      },
    });
    spotify.state = soloist({ codec: 'flac', bitrate: 700_000, sampleRate: 44_100 });
    const src = useNowPlayingSource();
    expect(src.state.value).toMatchObject({
      kind: 'spotify',
      badge: { label: 'FLAC 44.1', hires: false },
    });
    spotify.state = soloist({ codec: 'vorbis', bitrate: 160_000, sampleRate: 44_100 });
    expect(src.state.value.badge).toEqual({ label: 'OGG 160k', hires: false });
    spotify.state = soloist(null);
    expect(src.state.value.badge).toBeNull();

    // The account's playback, even with a Soloist that logged a format.
    const st = soloist({ codec: 'flac', bitrate: 700_000, sampleRate: 44_100 });
    spotify.state = { ...st, account: spotifyState().account, player: spotifyState().player };
    expect(src.state.value).toMatchObject({ kind: 'spotify', badge: null });
  });

  it('shows the format when the account plays on the launched Soloist', () => {
    const spotify = useSpotifyStore();
    const account = spotifyState({
      device: { id: 'dev-2', name: 'Test Mac', type: 'Computer', volume: 50, restricted: false },
    });
    spotify.state = {
      ...account,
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
          track: { ...account.player!.track!, artists: ['Test Artist'] },
          positionMs: 0,
          volume: 50,
          shuffle: false,
          repeatContext: false,
          repeatTrack: false,
          format: { codec: 'flac', bitrate: 700_000, sampleRate: 44_100 },
        },
      },
    };
    expect(spotify.followSoloist).toBe(true);
    expect(useNowPlayingSource().state.value).toMatchObject({
      kind: 'spotify',
      badge: { label: 'FLAC 44.1', hires: false },
    });
  });

  it("maps Spotify's repeat modes", async () => {
    const spotify = useSpotifyStore();
    const src = useNowPlayingSource();
    for (const [mode, shown] of [
      ['off', 'off'],
      ['context', 'all'],
      ['track', 'one'],
    ] as const) {
      spotify.state = spotifyState({ repeat: mode });
      await nextTick();
      expect(src.state.value.repeat).toBe(shown);
    }
  });

  it('sends the controls to the source shown', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    player.set(session('paused'));
    const src = useNowPlayingSource();

    await src.toggle();
    expect(urls().at(-1)).toMatch(/^\/api\/v1\/sessions\/.+\/play$/);

    spotify.state = spotifyState();
    await nextTick();
    const pause = vi.spyOn(spotify, 'pause').mockResolvedValue();
    const setRepeat = vi.spyOn(spotify, 'setRepeat').mockResolvedValue();
    const toggleMute = vi.spyOn(spotify, 'toggleMute').mockResolvedValue();
    const calls = fetchMock.mock.calls.length;
    await src.toggle();
    await src.cycleRepeat();
    await src.toggleMute();
    expect(pause).toHaveBeenCalledOnce();
    expect(setRepeat).toHaveBeenCalledWith('track');
    expect(toggleMute).toHaveBeenCalledOnce();
    expect(fetchMock.mock.calls.length).toBe(calls);
  });

  describe('muting Spotify', () => {
    // Spotify has no mute command, so the bar sets the volume to 0 and back.
    const volumes = () =>
      fetchMock.mock.calls
        .filter(([url]) => url === '/desktop/spotify/player/volume')
        .map(([, init]) => JSON.parse((init as RequestInit).body as string).volume as number);

    it('sets the volume to 0, then back to the level it had', async () => {
      const spotify = useSpotifyStore();
      spotify.state = spotifyState({}, 40);
      await nextTick();
      const src = useNowPlayingSource();

      await src.toggleMute();
      expect(volumes()).toEqual([0]);

      spotify.state = spotifyState({}, 0);
      await nextTick();
      await src.toggleMute();
      expect(volumes()).toEqual([0, 40]);
    });

    it('unmutes to 50 when no level is known', async () => {
      const spotify = useSpotifyStore();
      spotify.state = spotifyState({}, 0);
      await nextTick();
      await useNowPlayingSource().toggleMute();
      expect(volumes()).toEqual([50]);
    });

    it('unmutes to the level kept from an earlier visit', async () => {
      localStorage.setItem('brassy.spotify.unmuteVolume', '65');
      const spotify = useSpotifyStore();
      spotify.state = spotifyState({}, 0);
      await nextTick();
      await useNowPlayingSource().toggleMute();
      expect(volumes()).toEqual([65]);
    });

    it('keeps the last audible level for a reload', async () => {
      const spotify = useSpotifyStore();
      spotify.state = spotifyState({}, 40);
      await nextTick();
      spotify.state = spotifyState({}, 0);
      await nextTick();
      expect(localStorage.getItem('brassy.spotify.unmuteVolume')).toBe('40');
    });
  });

  it("shows a Spotify command's failure as a toast", async () => {
    const spotify = useSpotifyStore();
    spotify.state = spotifyState();
    const src = useNowPlayingSource();
    vi.spyOn(spotify, 'next').mockRejectedValue(new Error('No active device'));
    await src.next();
    expect(useToastsStore().toasts.map((t) => t.message)).toContain('No active device');
  });

  it('pauses a playing Brassy when Spotify resumes from the bar', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    spotify.state = spotifyState({ playing: false });
    const src = useNowPlayingSource();
    player.set(session('playing'));
    await nextTick();
    // Spotify starts from elsewhere and takes the bar, then pauses while Brassy plays on.
    spotify.state = spotifyState();
    await nextTick();
    spotify.state = spotifyState({ playing: false });
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');

    const play = vi.spyOn(spotify, 'play').mockResolvedValue();
    await src.toggle();
    expect(play).toHaveBeenCalledOnce();
    expect(urls().at(-1)).toMatch(/\/pause$/);
    expect(src.state.value.kind).toBe('spotify');
  });

  it("doesn't pause Brassy when Spotify resumes while Brassy is paused or detached", async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    spotify.state = spotifyState({ playing: false });
    const src = useNowPlayingSource();
    vi.spyOn(spotify, 'play').mockResolvedValue();
    spotify.state = spotifyState();
    await nextTick();
    spotify.state = spotifyState({ playing: false });
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');

    player.set(session('paused'));
    await src.toggle();
    player.set(session('playing', { detached: true }));
    await src.toggle();
    expect(src.state.value.kind).toBe('spotify');
    expect(urls().filter((u) => u.endsWith('/pause'))).toEqual([]);
  });

  it('switches to Spotify on request until Brassy starts again', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    player.set(session('playing'));
    spotify.state = spotifyState({ playing: false });
    const src = useNowPlayingSource();
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');

    src.select('spotify');
    expect(src.state.value.kind).toBe('spotify');
    expect(src.state.value.title).toBe('Sine');

    player.set(session('paused'));
    await nextTick();
    player.set(session('playing'));
    await nextTick();
    expect(src.state.value.kind).toBe('brassy');
  });

  it('takes the bar back when Brassy starts while it already plays', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    player.set(session('playing'));
    spotify.state = spotifyState({ playing: false });
    const src = useNowPlayingSource();
    await nextTick();
    src.select('spotify');
    expect(src.state.value.kind).toBe('spotify');

    // The session stays playing across the start, so no state change would show it.
    await usePlayback().playIndex(0);
    expect(src.state.value.kind).toBe('brassy');
  });

  it('keeps the bar when a start of Brassy fails', async () => {
    const player = usePlayerStore();
    const spotify = useSpotifyStore();
    player.set(session('paused'));
    spotify.state = spotifyState();
    const src = useNowPlayingSource();
    await nextTick();
    expect(src.state.value.kind).toBe('spotify');

    fetchMock.mockImplementation((url: string) =>
      Promise.resolve(
        url.endsWith('/play')
          ? Response.json({ error: { code: 'offline', message: 'offline' } }, { status: 409 })
          : new Response(null, { status: 204 }),
      ),
    );
    await usePlayback().playIndex(0);
    expect(src.state.value.kind).toBe('spotify');
  });
});
