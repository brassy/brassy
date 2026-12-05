import { mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import FormatBadge from '@/components/common/FormatBadge.vue';
import NowPlayingBar from './NowPlayingBar.vue';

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

  it('shows and controls Spotify while it plays', async () => {
    connected.value = true;
    const pinia = createPinia();
    setActivePinia(pinia);
    // A paused musicd track, whose format badge the bar would show.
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
    spotify.state = {
      soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
      account: { configured: true, connected: true, user: 'Listener', error: '', redirectUri: '' },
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
          album: 'Test Album',
          coverUrl: 'https://example.com/cover.jpg',
          durationMs: 200_000,
          url: '',
        },
        positionMs: 10_000,
        shuffle: false,
        repeat: 'off',
      },
      devices: [],
    };
    const pause = vi.spyOn(spotify, 'pause').mockResolvedValue();
    const w = mount(NowPlayingBar, {
      global: {
        plugins: [pinia],
        stubs: { RouterLink: { props: ['to'], template: '<a :data-to="to.name"><slot /></a>' } },
      },
    });

    expect(w.text()).toContain('Sine');
    expect(w.text()).toContain('Test Artist · on Living room');
    expect(w.get('a[data-to]').attributes('data-to')).toBe('spotify');
    expect(w.get('img').attributes('src')).toBe('https://example.com/cover.jpg');
    expect(w.find('button[aria-label="Mute"]').exists()).toBe(false);
    expect(w.findComponent(FormatBadge).exists()).toBe(false);

    await w.get('button[aria-label="Pause"]').trigger('click');
    expect(pause).toHaveBeenCalledOnce();
    w.unmount();
  });

  it('switches between musicd and Spotify while both have a track', async () => {
    connected.value = true;
    const pinia = createPinia();
    setActivePinia(pinia);
    usePlayerStore().set({
      deviceId: useDevicesStore().activeId,
      state: 'playing',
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
    const mountBar = () =>
      mount(NowPlayingBar, {
        global: { plugins: [pinia], stubs: { RouterLink: { template: '<a><slot /></a>' } } },
      });
    const w = mountBar();
    const group = () => w.find('[role="group"][aria-label="Player bar source"]');
    expect(group().exists()).toBe(false);

    spotify.state = {
      soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
      account: { configured: true, connected: true, user: 'Listener', error: '', redirectUri: '' },
      player: {
        device: {
          id: 'dev-1',
          name: 'Living room',
          type: 'Speaker',
          volume: 40,
          restricted: false,
        },
        playing: false,
        track: {
          uri: 'spotify:track:0000000000000000000001',
          name: 'Sine',
          artists: ['Test Artist'],
          album: 'Test Album',
          coverUrl: '',
          durationMs: 200_000,
          url: '',
        },
        positionMs: 0,
        shuffle: false,
        repeat: 'off',
      },
      devices: [],
    };
    await w.vm.$nextTick();
    expect(group().exists()).toBe(true);
    const buttons = group().findAll('button');
    expect(buttons.map((b) => b.text())).toEqual(['musicd', 'Spotify']);
    expect(buttons[0]!.attributes('aria-pressed')).toBe('true');

    const play = vi.spyOn(spotify, 'play').mockResolvedValue();
    await buttons[1]!.trigger('click');
    expect(group().findAll('button')[1]!.attributes('aria-pressed')).toBe('true');
    expect(w.text()).toContain('Sine');
    await w.get('button[aria-label="Play"]').trigger('click');
    expect(play).toHaveBeenCalledOnce();
    w.unmount();
  });
});
