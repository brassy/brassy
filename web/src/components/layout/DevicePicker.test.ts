import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, getActivePinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyDevice, SpotifyState } from '@/api/types';
import { useDevicesStore } from '@/stores/devices';
import { useSourceStore } from '@/stores/nowPlayingSource';
import { usePlayerStore } from '@/stores/player';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import DevicePicker from './DevicePicker.vue';

const device = (id: string, name: string) =>
  ({ id, name, driver: 'slimproto', online: true, settings: {} }) as never;

const sd = (id: string, name: string, patch: Partial<SpotifyDevice> = {}): SpotifyDevice => ({
  id,
  name,
  type: 'Speaker',
  active: false,
  volume: 50,
  restricted: false,
  soloist: false,
  ...patch,
});

/** The account playing on Living room (sp-1), with the given devices and playback. */
function spotifyState(
  patch: { devices?: SpotifyDevice[] | null; playing?: boolean; restricted?: boolean } = {},
): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: '', remote: false, snapshot: null },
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
        id: 'sp-1',
        name: 'Living room',
        type: 'Speaker',
        volume: 50,
        restricted: patch.restricted ?? false,
      },
      playing: patch.playing ?? true,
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
    devices: patch.devices === undefined ? [] : patch.devices,
  } as never;
}

/** Brassy playing on the selected player, this browser. */
function brassyPlaying() {
  usePlayerStore().set({
    deviceId: useDevicesStore().activeId,
    state: 'playing',
    index: 0,
    queueLength: 1,
    positionMs: 0,
    positionAt: 0,
    durationMs: 5000,
    online: true,
    track: { title: 'Local', artist: 'Someone', codec: 'flac', lossless: true },
    rev: 1,
  } as never);
}

const openPicker = async () => {
  const pinia = getActivePinia()!;
  const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
  await w.get('button[aria-haspopup]').trigger('click');
  return w;
};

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
    useSpotifyStore().state = spotifyState({
      devices: [
        sd('sp-1', 'Living room', { active: true }),
        sd('sp-2', 'Kitchen'),
        sd('sp-3', 'Car', { restricted: true }),
      ],
    });

    const source = useSourceStore();
    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    // Spotify plays, so the bar shows it and the picker names its device.
    expect(source.kind).toBe('spotify');
    expect(w.get('button[aria-haspopup]').text()).toBe('Living roomSpotify');
    await w.get('button[aria-haspopup]').trigger('click');
    // One mark only: the Spotify device, not Brassy's selected player.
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
    // Spotify plays, so it keeps playing on the device it moves to.
    expect(JSON.parse(String(init.body))).toEqual({ deviceId: 'sp-2', play: true });
    expect(w.find('[role="listbox"]').exists()).toBe(false);

    // Picking a Brassy player hands the bar back to Brassy.
    await w.get('button[aria-haspopup]').trigger('click');
    await w.get('[role="option"]').trigger('click');
    expect(source.kind).toBe('brassy');
    expect(w.get('button[aria-haspopup]').text()).not.toContain('Spotify');
    w.unmount();
  });

  it('labels a Spotify device whose name is a bare id, with the id as its tooltip', async () => {
    const fetch = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('')));
    vi.stubGlobal('fetch', fetch);
    const pinia = createPinia();
    setActivePinia(pinia);
    const id = '0123456789abcdef0123456789abcdef01234567';
    const state = spotifyState({
      devices: [
        sd('sp-1', 'Living room', { active: true }),
        sd('sp-2', id, { type: 'AVR' }),
        sd('sp-3', id.toUpperCase(), { type: 'Toaster', soloist: true }),
      ],
    });
    useSpotifyStore().state = state;

    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    await w.get('button[aria-haspopup]').trigger('click');
    const rows = w.findAll('[data-spotify-device]');
    // The raw type is left out of a labelled row's note; the Soloist tag stays.
    expect(rows.map((r) => r.text())).toEqual([
      'Living roomPlaying · Speaker',
      'Receiver',
      'Spotify deviceSoloist',
    ]);
    expect(rows[1]!.attributes('aria-label')).toBe('Move Spotify to Receiver');
    expect(rows[1]!.find('[title]').attributes('title')).toBe(id);
    expect(rows[0]!.find('[title]').exists()).toBe(false);

    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await flushPromises();
    w.unmount();
  });

  it('labels the device Spotify plays on in the button and keeps the id in its tooltip', () => {
    const pinia = createPinia();
    setActivePinia(pinia);
    const id = '0123456789abcdef0123456789abcdef01234567';
    const state = spotifyState({ devices: [sd('sp-1', id, { active: true, type: 'AVR' })] });
    state.player!.device = { ...state.player!.device!, name: id, type: 'AVR' };
    useSpotifyStore().state = state;

    const w = mount(DevicePicker, { global: { plugins: [pinia] }, attachTo: document.body });
    const button = w.get('button[aria-haspopup]');
    expect(button.text()).toBe('ReceiverSpotify');
    expect(button.attributes('aria-label')).toBe('Output device: Receiver');
    expect(button.find('[title]').attributes('title')).toBe(id);
    w.unmount();
  });

  describe("the note on Brassy's selected player", () => {
    const setup = (select: string | null, online = true) => {
      const pinia = createPinia();
      setActivePinia(pinia);
      const devices = useDevicesStore();
      const net = device('slimproto:a', 'Kitchen') as unknown as Record<string, unknown>;
      net.online = online;
      devices.setAll([net as never]);
      if (select) devices.select(select);
      useSpotifyStore().state = spotifyState({ devices: [sd('sp-1', 'Living room')] });
      return { devices, source: useSourceStore() };
    };

    it('says Brassy plays on the selected network player while the bar shows Spotify', async () => {
      setup('slimproto:a');
      const w = await openPicker();
      const rows = w.findAll('[role="option"]:not([data-spotify-device])');
      const kitchen = rows.find((r) => r.text().includes('Kitchen'))!;
      expect(kitchen.text()).toContain('Brassy plays here');
      expect(kitchen.attributes('aria-selected')).toBe('false');
      expect(w.findAll('[aria-selected="true"]')).toHaveLength(1);
      expect(w.get('[data-spotify-device="sp-1"]').attributes('aria-selected')).toBe('true');
      w.unmount();
    });

    it("puts the note on the local row when that is Brassy's player", async () => {
      const { devices } = setup(null);
      devices.select(devices.localId);
      const w = await openPicker();
      const local = w.findAll('[role="option"]')[0]!;
      expect(local.text()).toContain(devices.localLabel);
      expect(local.text()).toContain('Brassy plays here');
      const kitchen = w.findAll('[role="option"]').find((r) => r.text().includes('Kitchen'))!;
      expect(kitchen.text()).not.toContain('Brassy plays here');
      w.unmount();
    });

    it('shows no note while the bar is on Brassy', async () => {
      const { source } = setup('slimproto:a');
      source.select('brassy');
      const w = await openPicker();
      expect(w.text()).not.toContain('Brassy plays here');
      const kitchen = w.findAll('[role="option"]').find((r) => r.text().includes('Kitchen'))!;
      expect(kitchen.attributes('aria-selected')).toBe('true');
      w.unmount();
    });

    it('keeps Offline next to the note', async () => {
      setup('slimproto:a', false);
      const w = await openPicker();
      expect(w.text()).toContain('Offline · Brassy plays here');
      w.unmount();
    });
  });

  it('with no Spotify playback, marks and changes where a play starts, moving nothing', async () => {
    localStorage.clear();
    const fetch = vi.fn((_url: string, _init?: RequestInit) => Promise.resolve(new Response('')));
    vi.stubGlobal('fetch', fetch);
    setActivePinia(createPinia());
    const spotify = useSpotifyStore();
    spotify.state = {
      ...spotifyState({
        devices: [sd('sp-2', 'Kitchen'), sd('sp-4', 'Test Mac', { soloist: true })],
      }),
      player: null,
    };
    const w = await openPicker();
    const row = (id: string) => w.get(`[data-spotify-device="${id}"]`);
    // The Soloist until another device is picked.
    expect(row('sp-4').text()).toBe('Test MacStarts here · Speaker · Soloist');
    // The bar shows Brassy, whose player is the one selected option; the start device only says so.
    expect(row('sp-4').attributes('aria-selected')).toBe('false');
    expect(w.findAll('[aria-selected="true"]')).toHaveLength(1);
    expect(row('sp-2').attributes('aria-label')).toBe('Start Spotify on Kitchen');

    await row('sp-2').trigger('click');
    await flushPromises();
    expect(fetch.mock.calls.some(([, init]) => init?.method === 'POST')).toBe(false);
    expect(spotify.startDevice?.id).toBe('sp-2');
    expect(w.find('[role="listbox"]').exists()).toBe(false);
    w.unmount();
  });

  it('lists the Soloist once while it holds a paused track and the account plays nothing', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(new Response(''))),
    );
    setActivePinia(createPinia());
    const base = spotifyState({
      devices: [sd('sp-2', 'Kitchen'), sd('sp-4', 'Test Mac', { soloist: true })],
    });
    useSpotifyStore().state = {
      ...base,
      player: null,
      soloist: {
        ...base.soloist,
        deviceName: 'Test Mac',
        snapshot: {
          loggedIn: true,
          active: false,
          deviceName: 'Test Mac',
          playing: false,
          track: {
            uri: 'spotify:track:0000000000000000000002',
            name: 'Square',
            artists: null,
            album: '',
            coverUrl: '',
            durationMs: 100_000,
          },
          positionMs: 0,
          volume: 50,
          shuffle: false,
          repeatContext: false,
          repeatTrack: false,
        },
      },
    };
    const w = await openPicker();
    const rows = w.findAll('[data-spotify-device]');
    expect(rows.map((r) => r.attributes('data-spotify-device'))).toEqual(['sp-2', 'sp-4']);
    expect(rows[1]!.text()).toBe('Test MacStarts here · Paused · Speaker · Soloist');
    expect(rows[1]!.attributes('aria-label')).toBe('Show Spotify on Test Mac in the player bar');
    // Picking it shows the paused track in the bar, whose Play resumes it on the Soloist.
    await rows[1]!.trigger('click');
    expect(useSourceStore().kind).toBe('spotify');
    expect(w.get('button[aria-haspopup]').text()).toBe('Test MacSpotify');
    // Another device takes the paused track: it is marked and reads Paused, the Soloist is not.
    const open = async () => {
      if (!w.find('[role="listbox"]').exists())
        await w.get('button[aria-haspopup]').trigger('click');
    };
    await open();
    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await open();
    expect(w.findAll('[aria-selected="true"]')).toHaveLength(1);
    expect(w.get('[data-spotify-device="sp-2"]').attributes('aria-selected')).toBe('true');
    expect(w.get('[data-spotify-device="sp-2"]').text()).toBe('KitchenPaused · Speaker');
    expect(w.get('[data-spotify-device="sp-4"]').text()).not.toContain('Paused');
    w.unmount();
  });

  it("lists a Soloist missing from the account's devices while it holds a paused track and the account plays nothing", async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(new Response(''))),
    );
    setActivePinia(createPinia());
    const base = spotifyState({
      devices: [sd('sp-2', 'Kitchen')],
    });
    useSpotifyStore().state = {
      ...base,
      player: null,
      soloist: {
        ...base.soloist,
        deviceName: 'Test Mac',
        snapshot: {
          loggedIn: true,
          active: false,
          deviceName: 'Test Mac',
          playing: false,
          track: {
            uri: 'spotify:track:0000000000000000000002',
            name: 'Square',
            artists: null,
            album: '',
            coverUrl: '',
            durationMs: 100_000,
          },
          positionMs: 0,
          volume: 50,
          shuffle: false,
          repeatContext: false,
          repeatTrack: false,
        },
      },
    };
    const w = await openPicker();
    const rows = w.findAll('[data-spotify-device]');
    expect(rows).toHaveLength(2);
    expect(rows[0]!.attributes('aria-label')).toBe('Show Spotify on Test Mac in the player bar');
    await rows[0]!.trigger('click');
    expect(useSourceStore().kind).toBe('spotify');
    // Moved to Kitchen, the track is shown on Kitchen's own row, not on another one named for it.
    const open = async () => {
      if (!w.find('[role="listbox"]').exists())
        await w.get('button[aria-haspopup]').trigger('click');
    };
    await open();
    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await open();
    expect(w.findAll('[data-spotify-device]').map((r) => r.text())).toEqual([
      'KitchenPaused · Speaker',
    ]);
    expect(w.findAll('[aria-selected="true"]')).toHaveLength(1);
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
    meta.name = 'brassy-desktop-player';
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

  it('says Paused on the active device while Spotify is paused', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(new Response(''))),
    );
    setActivePinia(createPinia());
    useSpotifyStore().state = spotifyState({
      playing: false,
      devices: [sd('sp-1', 'Living room', { active: true })],
    });
    const w = await openPicker();
    expect(w.get('[data-spotify-device="sp-1"]').text()).toBe('Living roomPaused · Speaker');
    w.unmount();
  });

  it('pauses Brassy once a picked Spotify device took the playback', async () => {
    const state = spotifyState({
      playing: true,
      devices: [sd('sp-1', 'Living room', { active: true }), sd('sp-2', 'Kitchen')],
    });
    // The poll after the transfer answers the same state.
    const fetch = vi.fn((url: string) =>
      Promise.resolve(
        new Response(url.includes('/desktop/spotify/state') ? JSON.stringify(state) : ''),
      ),
    );
    vi.stubGlobal('fetch', fetch);
    setActivePinia(createPinia());
    brassyPlaying();
    useSpotifyStore().state = state;
    const source = useSourceStore();
    expect(source.kind).toBe('brassy');

    const w = await openPicker();
    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await flushPromises();
    const urls = fetch.mock.calls.map(([u]) => u);
    expect(urls[0]).toBe('/desktop/spotify/transfer');
    expect(urls).toContain(
      `/api/v1/sessions/${encodeURIComponent(useDevicesStore().activeId)}/pause`,
    );
    expect(source.kind).toBe('spotify');
    w.unmount();
  });

  it('starts nothing when a Spotify device is picked while Spotify is paused', async () => {
    const state = spotifyState({
      playing: false,
      devices: [sd('sp-1', 'Living room', { active: true }), sd('sp-2', 'Kitchen')],
    });
    const fetch = vi.fn((url: string) =>
      Promise.resolve(
        new Response(url.includes('/desktop/spotify/state') ? JSON.stringify(state) : ''),
      ),
    );
    vi.stubGlobal('fetch', fetch);
    setActivePinia(createPinia());
    brassyPlaying();
    useSpotifyStore().state = state;

    const w = await openPicker();
    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await flushPromises();
    const [url, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe('/desktop/spotify/transfer');
    expect(JSON.parse(String(init.body))).toEqual({ deviceId: 'sp-2', play: false });
    // Spotify stays paused, so Brassy isn't paused either.
    expect(fetch.mock.calls.map(([u]) => u).filter((u) => u.endsWith('/pause'))).toEqual([]);
    expect(useSourceStore().kind).toBe('spotify');
    w.unmount();
  });

  it('leaves Brassy and the bar alone when a Spotify transfer fails', async () => {
    const state = spotifyState({
      playing: false,
      devices: [sd('sp-1', 'Living room', { active: true }), sd('sp-2', 'Kitchen')],
    });
    const fetch = vi.fn((url: string) =>
      Promise.resolve(
        url.endsWith('/transfer')
          ? new Response('Device not found', { status: 404 })
          : new Response(url.includes('/desktop/spotify/state') ? JSON.stringify(state) : ''),
      ),
    );
    vi.stubGlobal('fetch', fetch);
    setActivePinia(createPinia());
    brassyPlaying();
    useSpotifyStore().state = state;

    const w = await openPicker();
    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await flushPromises();
    expect(fetch.mock.calls.map(([u]) => u).filter((u) => u.endsWith('/pause'))).toEqual([]);
    expect(useSourceStore().kind).toBe('brassy');
    expect(useToastsStore().toasts.map((t) => t.message)).toContain('Device not found');
    w.unmount();
  });

  it('holds a paused track on the picked device when Spotify refuses to move it', async () => {
    const state = spotifyState({
      playing: false,
      devices: [sd('sp-1', 'Living room', { active: true }), sd('sp-2', 'Kitchen')],
    });
    const fetch = vi.fn((url: string) =>
      Promise.resolve(
        url.endsWith('/transfer')
          ? new Response("Spotify didn't take the command", { status: 502 })
          : new Response(url.includes('/desktop/spotify/state') ? JSON.stringify(state) : ''),
      ),
    );
    vi.stubGlobal('fetch', fetch);
    setActivePinia(createPinia());
    brassyPlaying();
    const spotify = useSpotifyStore();
    spotify.state = state;

    let w = await openPicker();
    await w.get('[data-spotify-device="sp-2"]').trigger('click');
    await flushPromises();
    expect(useToastsStore().toasts).toEqual([]);
    expect(useSourceStore().kind).toBe('spotify');
    expect(spotify.held).toBe(true);
    expect(spotify.nowPlaying).toMatchObject({ deviceName: 'Kitchen', playing: false });
    w.unmount();

    w = await openPicker();
    const rows = w.findAll('[data-spotify-device]');
    expect(rows.map((r) => r.text())).toEqual(['Living roomSpeaker', 'KitchenPaused · Speaker']);
    expect(rows[1]!.attributes('aria-selected')).toBe('true');
    // Picking the device it is paused on drops the hold, with no second transfer.
    fetch.mockClear();
    await rows[0]!.trigger('click');
    await flushPromises();
    expect(fetch.mock.calls.map(([u]) => u).filter((u) => u.endsWith('/transfer'))).toEqual([]);
    expect(spotify.held).toBe(false);
    w.unmount();
  });

  it('hands the bar to Spotify on a restricted device it plays on, without a command', async () => {
    const fetch = vi.fn((_url: string) => Promise.resolve(new Response('')));
    vi.stubGlobal('fetch', fetch);
    setActivePinia(createPinia());
    useSpotifyStore().state = spotifyState({
      restricted: true,
      devices: [sd('sp-1', 'Car', { active: true, restricted: true })],
    });
    const source = useSourceStore();
    source.select('brassy');

    const w = await openPicker();
    const row = w.get('[data-spotify-device="sp-1"]');
    expect(row.attributes('disabled')).toBeUndefined();
    expect(row.attributes('aria-label')).toBe('Show Spotify on Car in the player bar');
    await row.trigger('click');
    await flushPromises();
    expect(source.kind).toBe('spotify');
    expect(fetch).not.toHaveBeenCalled();
    w.unmount();
  });

  it('offers the device Spotify plays on while the device list lacks it', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(new Response(''))),
    );
    for (const devices of [null, [sd('sp-2', 'Kitchen')]]) {
      setActivePinia(createPinia());
      useSpotifyStore().state = spotifyState({ devices });
      const source = useSourceStore();
      source.select('brassy');

      const w = await openPicker();
      const row = w.get('[data-spotify-device=""]');
      expect(row.text()).toBe('Living roomPlaying · Speaker');
      await row.trigger('click');
      expect(source.kind).toBe('spotify');
      w.unmount();
    }
  });

  it('labels the row for the playing device the list lacks when its name is a bare id', async () => {
    setActivePinia(createPinia());
    const id = '0123456789abcdef0123456789abcdef01234567';
    const state = spotifyState({ devices: null });
    state.player!.device = { ...state.player!.device!, name: id, type: 'AVR' };
    useSpotifyStore().state = state;

    const w = await openPicker();
    const row = w.get('[data-spotify-device=""]');
    expect(row.text()).toBe('ReceiverPlaying');
    expect(row.find('[title]').attributes('title')).toBe(id);
    w.unmount();
  });

  it('adds no outside-click listener when it closes before the listener would be added', () => {
    vi.useFakeTimers();
    try {
      setActivePinia(createPinia());
      const add = vi.spyOn(document, 'addEventListener');
      const w = mount(DevicePicker, {
        global: { plugins: [getActivePinia()!] },
        attachTo: document.body,
      });
      void w.get('button[aria-haspopup]').trigger('click');
      w.unmount();
      vi.runOnlyPendingTimers();
      expect(add.mock.calls.filter(([type]) => type === 'click')).toEqual([]);
    } finally {
      vi.useRealTimers();
    }
  });
});
