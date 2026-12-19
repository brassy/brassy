import { QueryClient } from '@tanstack/vue-query';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { useToastsStore } from '@/stores/toasts';

class FakeSocket {
  static urls: string[] = [];
  static last: FakeSocket | null = null;
  static readonly OPEN = 1;
  readyState = 0;
  onopen: (() => void) | null = null;
  onmessage: ((m: { data: string }) => void) | null = null;
  onclose: (() => void) | null = null;
  constructor(url: string) {
    FakeSocket.urls.push(url);
    FakeSocket.last = this;
  }
  receive(type: string, data: unknown) {
    this.onmessage?.({ data: JSON.stringify({ type, data, ts: 0 }) });
  }
  send() {}
  close() {}
}

// The composable keeps its socket and player in module state: each test loads it afresh.
async function start(queryClient = new QueryClient()) {
  const mod = await import('./useEventsSocket');
  mod.startEventsSocket(queryClient);
  const params = new URL(FakeSocket.urls.at(-1)!).searchParams;
  return { mod, params };
}

describe('startEventsSocket', () => {
  beforeEach(() => {
    vi.resetModules();
    FakeSocket.urls = [];
    vi.stubGlobal('WebSocket', FakeSocket);
    setActivePinia(createPinia());
  });
  afterEach(() => {
    vi.unstubAllGlobals();
    document.head.querySelector('meta[name="brassy-desktop-player"]')?.remove();
  });

  it('registers a browser player in a browser', async () => {
    const { mod, params } = await start();
    expect(params.get('player')).toBe('1');
    expect(params.get('name')).toBeTruthy();
    expect(mod.browserPlayer()).not.toBeNull();
    mod.stopEventsSocket();
  });

  it('sends media keys to the own player of This browser, whatever device is selected', async () => {
    const handlers = new Map<string, (d: { seekTime?: number }) => void>();
    Object.defineProperty(navigator, 'mediaSession', {
      value: {
        setActionHandler: (a: string, h: (d: { seekTime?: number }) => void) => handlers.set(a, h),
        setPositionState: vi.fn(),
      },
      configurable: true,
    });
    try {
      const { api } = await import('@/api/client');
      const next = vi.spyOn(api, 'next').mockResolvedValue({} as never);
      const previous = vi.spyOn(api, 'previous').mockResolvedValue({} as never);
      const seek = vi.spyOn(api, 'seek').mockResolvedValue({} as never);
      const { useDevicesStore } = await import('@/stores/devices');
      const devices = useDevicesStore();
      const { mod } = await start();
      devices.select('slimproto:other');
      handlers.get('nexttrack')!({});
      handlers.get('previoustrack')!({});
      handlers.get('seekto')!({ seekTime: 12.5 });
      expect(next).toHaveBeenCalledWith(devices.browserId);
      expect(previous).toHaveBeenCalledWith(devices.browserId);
      expect(seek).toHaveBeenCalledWith(devices.browserId, 12500);
      expect(devices.activeId).not.toBe(devices.browserId);
      mod.stopEventsSocket();
    } finally {
      // @ts-expect-error removing the stub
      delete navigator.mediaSession;
    }
  });

  it('registers no browser player in the desktop app', async () => {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = 'slimproto:02:00:00:00:00:02';
    document.head.append(meta);
    const { mod, params } = await start();
    expect(params.get('client')).toBeTruthy();
    expect(params.has('player')).toBe(false);
    expect(params.has('name')).toBe(false);
    expect(mod.browserPlayer()).toBeNull();
    mod.stopEventsSocket();
  });

  it('tells the app that Brassy was updated instead of reloading', async () => {
    const meta = document.createElement('meta');
    meta.name = 'brassy-desktop-player';
    meta.content = 'slimproto:02:00:00:00:00:02';
    document.head.append(meta);
    const reload = vi.fn();
    vi.stubGlobal('location', { ...location, reload });
    const { mod } = await start();
    FakeSocket.last!.receive('hello', { version: '1.0.0' });
    FakeSocket.last!.receive('hello', { version: '1.1.0' });
    expect(reload).not.toHaveBeenCalled();
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      'Brassy was updated. Update the desktop app if something stops working.',
    ]);
    mod.stopEventsSocket();
  });

  it('leaves the queue and the Spotify queries alone when the library changes', async () => {
    const queryClient = new QueryClient();
    const { mod } = await start(queryClient);
    const keys = [['albums'], ['queue', 'dev'], ['spotify-recent'], ['spotify-playlists']];
    for (const k of keys) queryClient.setQueryData(k, 1);
    const invalidated = () =>
      keys.filter((k) => queryClient.getQueryState(k)?.isInvalidated).map((k) => k[0]);
    FakeSocket.last!.receive('library.changed', {});
    expect(invalidated()).toEqual(['albums']);
    for (const k of keys) queryClient.setQueryData(k, 1);
    FakeSocket.last!.receive('annotations.changed', {});
    expect(invalidated()).toEqual(['albums']);
    mod.stopEventsSocket();
  });
});
