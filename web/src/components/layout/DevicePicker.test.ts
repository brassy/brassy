import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import DevicePicker from './DevicePicker.vue';

const device = (id: string, name: string) =>
  ({ id, name, driver: 'slimproto', online: true, settings: {} }) as never;

describe('DevicePicker', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('moves playback to another player from the menu', async () => {
    const fetch = vi.fn((_url: string, _init?: RequestInit) =>
      Promise.resolve(new Response(JSON.stringify({ deviceId: 'slimproto:b', rev: 1 }))),
    );
    vi.stubGlobal('fetch', fetch);
    const pinia = createPinia();
    setActivePinia(pinia);
    const devices = useDevicesStore();
    const player = usePlayerStore();
    devices.setAll([device('slimproto:a', 'Living room'), device('slimproto:b', 'Kitchen')]);
    devices.select('slimproto:a');
    player.setAll(
      [
        {
          deviceId: 'slimproto:a',
          state: 'playing',
          index: 0,
          queueLength: 3,
          positionMs: 1000,
          positionAt: 0,
          durationMs: 5000,
          online: true,
          rev: 1,
        } as never,
      ],
      true,
    );

    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    await w.get('button[aria-haspopup]').trigger('click');
    const moves = w
      .findAll('button[aria-label^="Move playback"]')
      .map((b) => b.attributes('aria-label'));
    // Every player but the one playing can take over.
    expect(moves).toEqual([
      'Move playback from Living room to this browser',
      'Move playback from Living room to Kitchen',
    ]);

    await w.get('button[aria-label$="to Kitchen"]').trigger('click');
    await flushPromises();
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/api/v1/sessions/slimproto%3Aa/transfer');
    expect(JSON.parse(String(init.body))).toEqual({ toDeviceId: 'slimproto:b' });
    expect(devices.activeId).toBe('slimproto:b');
    expect(w.find('[role="listbox"]').exists()).toBe(false);
    w.unmount();
  });

  it('lists the Spotify devices and moves Spotify playback to one', async () => {
    const fetch = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('')));
    vi.stubGlobal('fetch', fetch);
    const pinia = createPinia();
    setActivePinia(pinia);
    const spotify = useSpotifyStore();
    const sd = (id: string, name: string, patch = {}) => ({
      id,
      name,
      type: 'Speaker',
      active: false,
      volume: 50,
      restricted: false,
      soloist: false,
      ...patch,
    });
    spotify.state = {
      soloist: { mode: 'off', state: 'off', deviceName: '', remote: false, snapshot: null },
      account: { configured: true, connected: true, user: 'Listener', error: '', redirectUri: '' },
      player: {
        device: { id: 'sp-1', name: 'Living room', type: 'Speaker', volume: 50, restricted: false },
        playing: true,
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
      devices: [
        sd('sp-1', 'Living room', { active: true }),
        sd('sp-2', 'Kitchen'),
        sd('sp-3', 'Car', { restricted: true }),
      ],
    } as never;

    const source = useSourceStore();
    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    // Spotify plays, so the bar shows it and the picker names its device.
    expect(source.kind).toBe('spotify');
    expect(w.get('button[aria-haspopup]').text()).toBe('Living roomSpotify');
    await w.get('button[aria-haspopup]').trigger('click');
    // One mark only: the Spotify device, not musicd's selected player.
    expect(w.findAll('[aria-selected="true"]')).toHaveLength(1);
    const rows = w.findAll('[data-spotify-device]');
    expect(rows.map((r) => r.text())).toEqual([
      'Living roomPlaying · Speaker',
      'KitchenSpeaker',
      "CarCan't be controlled from here",
    ]);
    expect(rows[0]!.attributes('aria-selected')).toBe('true');
    expect(rows[2]!.attributes('disabled')).toBeDefined();

    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await flushPromises();
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/desktop/spotify/transfer');
    expect(JSON.parse(String(init.body))).toEqual({ deviceId: 'sp-2', play: true });
    expect(w.find('[role="listbox"]').exists()).toBe(false);

    // Picking a musicd player hands the bar back to musicd.
    await w.get('button[aria-haspopup]').trigger('click');
    await w.get('[role="option"]').trigger('click');
    expect(source.kind).toBe('musicd');
    expect(w.get('button[aria-haspopup]').text()).not.toContain('Spotify');
    w.unmount();
  });

  it('shows no Spotify section without a connected account', async () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    await w.get('button[aria-haspopup]').trigger('click');
    expect(w.text()).not.toContain('Spotify');
    w.unmount();
  });

  it("asks for the page's Spotify state while it is open, so the devices are fresh", async () => {
    const meta = document.createElement('meta');
    meta.name = 'musicd-desktop-player';
    meta.content = 'desktop:test';
    document.head.append(meta);
    const fetch = vi.fn((_url: string) => Promise.resolve(new Response('{}')));
    vi.stubGlobal('fetch', fetch);
    const pinia = createPinia();
    setActivePinia(pinia);
    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    try {
      await w.get('button[aria-haspopup]').trigger('click');
      expect(fetch.mock.calls.map(([u]) => u)).toEqual(['/desktop/spotify/state']);
    } finally {
      w.unmount();
      meta.remove();
    }
  });
});
