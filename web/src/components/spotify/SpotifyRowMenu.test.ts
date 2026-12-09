import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyState } from '@/api/types';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import SpotifyRowMenu from './SpotifyRowMenu.vue';

const trackUri = 'spotify:track:0000000000000000000001';
const episodeUri = 'spotify:episode:0000000000000000000002';

const mac = {
  id: 'dev-mac',
  name: 'Test Mac',
  type: 'Computer',
  active: false,
  volume: 50,
  restricted: false,
  soloist: true,
};

function state(patch: Partial<SpotifyState> = {}, connected = true): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account: {
      configured: true,
      connected,
      user: 'Listener',
      error: '',
      redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
      reconnect: false,
    },
    player: null,
    devices: [mac],
    ...patch,
  };
}

const playing = state({
  player: {
    device: { id: 'dev-1', name: 'Living room', type: 'Speaker', volume: 40, restricted: false },
    playing: true,
    track: {
      uri: 'spotify:track:0000000000000000000009',
      name: 'Now',
      artists: [],
      album: '',
      coverUrl: '',
      durationMs: 1000,
      url: '',
    },
    context: null,
    positionMs: 0,
    shuffle: false,
    repeat: 'off',
  },
});

let wrapper: VueWrapper | undefined;

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

/** saved is what contains answers; fail makes the given method answer 409. */
function setup(
  opts: { uri?: string; current?: SpotifyState; saved?: boolean; fail?: string } = {},
) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    if (method === opts.fail) {
      return Promise.resolve(new Response('Reconnect Spotify to allow this', { status: 409 }));
    }
    if (url.startsWith('/desktop/spotify/library/contains')) {
      return Promise.resolve(new Response(JSON.stringify({ saved: [!!opts.saved] })));
    }
    return Promise.resolve(new Response(null, { status: 204 }));
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = opts.current ?? state();
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const host = document.createElement('div');
  document.body.append(host);
  wrapper = mount(SpotifyRowMenu, {
    props: { uri: opts.uri ?? trackUri, label: 'Sine 1' },
    attachTo: host,
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
  });
  const sent = (method: string) =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === method)
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  const open = async () => {
    await wrapper!.get('[data-testid="spotify-row-menu"]').trigger('click');
    await flushPromises();
  };
  return { wrapper, fetchMock, sent, open };
}

describe('SpotifyRowMenu', () => {
  it('opens on a click and lists Add to queue and Save to Liked Songs', async () => {
    const { wrapper, sent, open } = setup();
    expect(wrapper.find('[role="menu"]').exists()).toBe(false);
    await open();
    const items = wrapper.findAll('[role="menuitem"]').map((i) => i.text());
    expect(items).toEqual(['Add to queue', 'Save to Liked Songs', 'Add to playlist…']);
    expect(sent('POST')).toEqual([]);
  });

  it('shows no button without an account or for a local file', () => {
    expect(
      setup({ current: state({}, false) })
        .wrapper.find('button')
        .exists(),
    ).toBe(false);
    wrapper?.unmount();
    expect(setup({ uri: 'spotify:local:a:b:c:1' }).wrapper.find('button').exists()).toBe(false);
  });

  it('offers an episode Add to queue and Add to playlist only', async () => {
    const { wrapper, fetchMock, open } = setup({ uri: episodeUri });
    await open();
    expect(wrapper.findAll('[role="menuitem"]').map((i) => i.text())).toEqual([
      'Add to queue',
      'Add to playlist…',
    ]);
    expect(fetchMock.mock.calls.map(([u]) => u)).toEqual([]);
  });

  it('queues on the start device while the account is idle', async () => {
    const { wrapper, sent, open } = setup();
    await open();
    await wrapper.get('[data-testid="spotify-row-menu-queue"]').trigger('click');
    await flushPromises();
    expect(sent('POST')).toEqual([
      ['/desktop/spotify/queue', { uri: trackUri, deviceId: 'dev-mac' }],
    ]);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Added to queue']);
    expect(wrapper.find('[role="menu"]').exists()).toBe(false);
  });

  it('queues on no device named while the account plays', async () => {
    const { wrapper, sent, open } = setup({ current: playing });
    await open();
    await wrapper.get('[data-testid="spotify-row-menu-queue"]').trigger('click');
    await flushPromises();
    expect(sent('POST')).toEqual([['/desktop/spotify/queue', { uri: trackUri }]]);
  });

  it('disables Add to queue with no device to take it', async () => {
    const { wrapper, sent, open } = setup({ current: state({ devices: [] }) });
    await open();
    const item = wrapper.get('[data-testid="spotify-row-menu-queue"]');
    expect(item.attributes('disabled')).toBeDefined();
    await item.trigger('click');
    expect(sent('POST')).toEqual([]);
  });

  it('saves a track that is not in Liked Songs', async () => {
    const { wrapper, fetchMock, sent, open } = setup({ saved: false });
    await open();
    expect(fetchMock.mock.calls[0]![0]).toBe(
      `/desktop/spotify/library/contains?uris=${encodeURIComponent(trackUri)}`,
    );
    const item = wrapper.get('[data-testid="spotify-row-menu-save"]');
    expect(item.text()).toBe('Save to Liked Songs');
    await item.trigger('click');
    await flushPromises();
    expect(sent('PUT')).toEqual([['/desktop/spotify/library', { uris: [trackUri] }]]);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Saved to Liked Songs']);
  });

  it('removes a track that is in Liked Songs', async () => {
    const { wrapper, sent, open } = setup({ saved: true });
    await open();
    const item = wrapper.get('[data-testid="spotify-row-menu-save"]');
    expect(item.text()).toBe('Remove from Liked Songs');
    await item.trigger('click');
    await flushPromises();
    expect(sent('DELETE')).toEqual([['/desktop/spotify/library', { uris: [trackUri] }]]);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Removed from Liked Songs']);
  });

  it('holds the save item until Spotify has answered', async () => {
    const { wrapper } = setup();
    vi.stubGlobal('fetch', () => new Promise(() => {}));
    await wrapper.get('[data-testid="spotify-row-menu"]').trigger('click');
    const item = wrapper.get('[data-testid="spotify-row-menu-save"]');
    expect(item.text()).toBe('…');
    expect(item.attributes('disabled')).toBeDefined();
  });

  it('toasts the error of a failed save', async () => {
    const { wrapper, open } = setup({ fail: 'PUT' });
    await open();
    await wrapper.get('[data-testid="spotify-row-menu-save"]').trigger('click');
    await flushPromises();
    const toasts = useToastsStore().toasts;
    expect(toasts).toMatchObject([{ message: 'Reconnect Spotify to allow this', kind: 'error' }]);
  });

  it('toasts a failed queue call', async () => {
    const { wrapper, open } = setup({ fail: 'POST' });
    await open();
    await wrapper.get('[data-testid="spotify-row-menu-queue"]').trigger('click');
    await flushPromises();
    expect(useToastsStore().toasts).toMatchObject([
      { message: 'Reconnect Spotify to allow this', kind: 'error' },
    ]);
  });

  it('closes on Escape wherever focus is, and returns focus to its button', async () => {
    const { wrapper, open } = setup();
    await open();
    expect(document.activeElement).toBe(document.body);
    document.body.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
    await flushPromises();
    expect(wrapper.find('[role="menu"]').exists()).toBe(false);
    expect(document.activeElement).toBe(wrapper.get('[data-testid="spotify-row-menu"]').element);
  });

  it('toasts a failed read of the saved state and keeps Save disabled', async () => {
    const { wrapper, sent, open } = setup({ fail: 'GET' });
    await open();
    const item = wrapper.get('[data-testid="spotify-row-menu-save"]');
    expect(item.text()).toBe('Save to Liked Songs');
    expect(item.attributes('disabled')).toBeDefined();
    await item.trigger('click');
    expect(sent('PUT')).toEqual([]);
    expect(useToastsStore().toasts).toMatchObject([
      { message: 'Reconnect Spotify to allow this', kind: 'error' },
    ]);
  });

  it('closes and opens the playlist dialog on Add to playlist', async () => {
    const { wrapper, open } = setup();
    await open();
    await wrapper.get('[data-testid="spotify-row-menu-playlist"]').trigger('click');
    await flushPromises();
    expect(wrapper.find('[role="menu"]').exists()).toBe(false);
    const dialog = document.body.querySelector('dialog')!;
    expect(dialog.getAttribute('aria-label')).toBe('Add “Sine 1” to a playlist');
    dialog.dispatchEvent(new MouseEvent('click', { bubbles: true }));
    await flushPromises();
    expect(document.body.querySelector('dialog')).toBeNull();
  });

  it('closes on a click outside', async () => {
    const { wrapper, open } = setup();
    await open();
    document.body.click();
    await flushPromises();
    expect(wrapper.find('[role="menu"]').exists()).toBe(false);
  });
});
