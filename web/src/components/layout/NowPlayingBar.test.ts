import { mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { connected } from '@/lib/connection';
import { useDevicesStore } from '@/stores/devices';
import { usePlayerStore } from '@/stores/player';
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
});
