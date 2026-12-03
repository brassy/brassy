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
async function start() {
  const mod = await import('./useEventsSocket');
  mod.startEventsSocket(new QueryClient());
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
    document.head.querySelector('meta[name="musicd-desktop-player"]')?.remove();
  });

  it('registers a browser player in a browser', async () => {
    const { mod, params } = await start();
    expect(params.get('player')).toBe('1');
    expect(params.get('name')).toBeTruthy();
    expect(mod.browserPlayer()).not.toBeNull();
    mod.stopEventsSocket();
  });

  it('registers no browser player in the desktop app', async () => {
    const meta = document.createElement('meta');
    meta.name = 'musicd-desktop-player';
    meta.content = 'slimproto:02:00:00:00:00:02';
    document.head.append(meta);
    const { mod, params } = await start();
    expect(params.get('client')).toBeTruthy();
    expect(params.has('player')).toBe(false);
    expect(params.has('name')).toBe(false);
    expect(mod.browserPlayer()).toBeNull();
    mod.stopEventsSocket();
  });

  it('tells the app that musicd was updated instead of reloading', async () => {
    const meta = document.createElement('meta');
    meta.name = 'musicd-desktop-player';
    meta.content = 'slimproto:02:00:00:00:00:02';
    document.head.append(meta);
    const reload = vi.fn();
    vi.stubGlobal('location', { ...location, reload });
    const { mod } = await start();
    FakeSocket.last!.receive('hello', { version: '1.0.0' });
    FakeSocket.last!.receive('hello', { version: '1.1.0' });
    expect(reload).not.toHaveBeenCalled();
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      'musicd was updated. Update the desktop app if something stops working.',
    ]);
    mod.stopEventsSocket();
  });
});
