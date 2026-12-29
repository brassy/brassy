import { mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState, SpotifyTrack } from '@/api/types';
import { useSpotifySearch } from '@/composables/useSpotifySearch';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import FormatBadge from '@/components/common/FormatBadge.vue';
import NowPlayingBar from './NowPlayingBar.vue';

/** The account plays a track on a speaker. */
const spotifyPlaying = (): SpotifyState => ({
  soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
  account: {
    configured: true,
    connected: true,
    user: 'Listener',
    error: '',
    redirectUri: '',
    reconnect: false,
  },
  player: {
    device: {
      id: 'dev-1',
      name: 'Living room',
      type: 'Speaker',
      volume: 40,
      restricted: false,
    },
    playing: true,
    track: {
      uri: 'spotify:track:0000000000000000000001',
      name: 'Sine',
      artists: ['Test Artist'],
      artistUris: ['spotify:artist:0000000000000000000002'],
      album: 'Test Album',
      albumUri: 'spotify:album:0000000000000000000003',
      coverUrl: 'https://example.com/cover.jpg',
      durationMs: 200_000,
      url: '',
    },
    positionMs: 10_000,
    shuffle: false,
    repeat: 'off',
  },
  devices: [],
});

describe('NowPlayingBar', () => {
  afterEach(() => {
    vi.useRealTimers();
    connected.value = false;
  });

  it('shows the spinner only for a load that takes a while', async () => {
    vi.useFakeTimers();
    connected.value = true;
    const pinia = createPinia();
    setActivePinia(pinia);
    const devices = useDevicesStore();
    const player = usePlayerStore();
    const session = (state: string, rev: number) =>
      ({
        deviceId: devices.activeId,
        state,
        index: 0,
        queueLength: 2,
        positionMs: 0,
        positionAt: 0,
        durationMs: 5000,
        online: true,
        rev,
      }) as never;
    player.set(session('playing', 1));
    const w = mount(NowPlayingBar, {
      global: { plugins: [pinia], stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    });
    const button = () => w.get('button[aria-busy]');

    // A quick load, as when skipping to the next track: pause throughout, no spinner.
    player.set(session('loading', 2));
    await vi.advanceTimersByTimeAsync(250);
    expect(button().attributes('aria-busy')).toBe('false');
    expect(button().attributes('aria-label')).toBe('Pause');
    player.set(session('playing', 3));
    await vi.advanceTimersByTimeAsync(1000);
    expect(button().attributes('aria-busy')).toBe('false');

    // A slow one shows the spinner.
    player.set(session('loading', 4));
    await vi.advanceTimersByTimeAsync(750);
    expect(button().attributes('aria-busy')).toBe('true');
    w.unmount();
  });

  /** The bar with the Soloist's paused track, of uri, moved to Kitchen. */
  function mountHeld(uri?: string) {
    connected.value = true;
    const pinia = createPinia();
    setActivePinia(pinia);
    const spotify = useSpotifyStore();
    const base = spotifyPlaying();
    const track = { ...base.player!.track!, artists: ['Test Artist'] };
    if (uri) track.uri = uri;
    spotify.state = {
      ...base,
      player: null,
      devices: [
        {
          id: 'dev-2',
          name: 'Kitchen',
          type: 'Speaker',
          active: false,
          volume: 30,
          restricted: false,
          soloist: false,
        },
      ],
      soloist: {
        ...base.soloist,
        snapshot: {
          loggedIn: true,
          active: false,
          deviceName: 'Test Mac',
          playing: false,
          track,
          positionMs: 0,
          volume: 50,
          shuffle: false,
          repeatContext: false,
          repeatTrack: false,
        },
      },
    };
    spotify.setStart('dev-2');
    useSourceStore().select('spotify');
    const w = mount(NowPlayingBar, {
      global: {
        plugins: [pinia],
        stubs: { RouterLink: { props: ['to'], template: '<a :data-to="to.name"><slot /></a>' } },
      },
    });
    const off = (label: string) => w.get(`button[aria-label="${label}"]`).attributes('disabled');
    return { spotify, w, off };
  }

  it('shows a paused Soloist track moved to another device with only Play and seek enabled', async () => {
    const { spotify, w, off } = mountHeld();
    const play = vi.spyOn(spotify, 'play').mockResolvedValue();
    expect(w.text()).toContain('on Kitchen');
    expect(w.text()).not.toContain('Soloist');
    expect(off('Play')).toBeUndefined();
    for (const label of ['Shuffle', 'Previous track', 'Next track', 'Repeat: off']) {
      expect(off(label)).toBeDefined();
    }
    expect(w.find('button[aria-label="Mute"]').exists()).toBe(false);
    expect(w.get('input[aria-label="Volume"]').attributes('disabled')).toBeDefined();
    await w.get('button[aria-label="Play"]').trigger('click');
    expect(play).toHaveBeenCalled();
    w.unmount();
  });

  it("disables Play, saying why, for a moved episode it can't resume", () => {
    const { w, off } = mountHeld('spotify:episode:0000000000000000000003');
    expect(w.text()).toContain("can't be resumed there");
    expect(off('Play')).toBeDefined();
    w.unmount();
  });

  /** The bar while the account plays spotifyPlaying's track with patch over it. */
  function mountSpotify(patch: Partial<SpotifyTrack>) {
    const pinia = createPinia();
    setActivePinia(pinia);
    const state = spotifyPlaying();
    Object.assign(state.player!.track!, patch);
    useSpotifyStore().state = state;
    useSourceStore().select('spotify');
    return mount(NowPlayingBar, {
      global: { plugins: [pinia], stubs: { RouterLink: { template: '<a><slot /></a>' } } },
    });
  }

  it("links Spotify's icon to the playing track", () => {
    const url = 'https://open.spotify.com/track/0000000000000000000001';
    const wrapper = mountSpotify({ url });
    const link = wrapper.get('[data-testid="np-spotify"]');
    expect(link.attributes('href')).toBe(url);
    expect(link.find('[data-testid="spotify-logo"]').exists()).toBe(true);
    wrapper.unmount();
  });

  it('marks an explicit Spotify track', () => {
    const wrapper = mountSpotify({ explicit: true });
    expect(wrapper.find('[data-testid="explicit-badge"]').exists()).toBe(true);
    wrapper.unmount();
  });

  it('shows and controls Spotify while it plays', async () => {
    connected.value = true;
    const pinia = createPinia();
    setActivePinia(pinia);
    // A paused Brassy track, whose format badge the bar would show.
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
      track: { title: 'Local', artist: 'Someone', codec: 'flac', lossless: true },
      rev: 1,
    } as never);
    const spotify = useSpotifyStore();
    spotify.state = spotifyPlaying();
    const pause = vi.spyOn(spotify, 'pause').mockResolvedValue();
    const w = mount(NowPlayingBar, {
      global: {
        plugins: [pinia],
        stubs: { RouterLink: { props: ['to'], template: '<a :data-to="to.name"><slot /></a>' } },
      },
    });

    expect(w.text()).toContain('Sine');
    expect(w.text()).toContain('Test Artist · Test Album · on Living room');
    expect(w.get('a[data-to]').attributes('data-to')).toBe('spotify');
    expect(w.get('img').attributes('src')).toBe('https://example.com/cover.jpg');
    expect(w.find('button[aria-label="Mute"]').exists()).toBe(true);
    expect(w.findComponent(FormatBadge).exists()).toBe(false);
    expect(w.find('[data-testid="spotify-artist-link"]').text()).toBe('Test Artist');
    expect(w.find('[data-testid="spotify-album-link"]').text()).toBe('Test Album');

    await w.get('button[aria-label="Pause"]').trigger('click');
    expect(pause).toHaveBeenCalledOnce();
    w.unmount();
  });

  it.each([
    ['closes', 'Spotify', true],
    ['keeps', 'brassy', false],
  ])('%s the Spotify search on a click on the track of %s', async (_, __, spotifyPlays) => {
    const pinia = createPinia();
    setActivePinia(pinia);
    if (spotifyPlays) useSpotifyStore().state = spotifyPlaying();
    const search = useSpotifySearch();
    search.show();
    const w = mount(NowPlayingBar, {
      global: {
        plugins: [pinia],
        stubs: { RouterLink: { props: ['to'], template: '<a :data-to="to.name"><slot /></a>' } },
      },
    });
    try {
      await w.findAll('a[data-to]')[1]!.trigger('click');
      expect(search.open.value).toBe(!spotifyPlays);
    } finally {
      w.unmount();
      search.reset();
    }
  });
});
