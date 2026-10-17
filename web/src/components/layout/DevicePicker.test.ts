import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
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
});
