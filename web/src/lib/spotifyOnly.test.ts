import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { loadSpotifyOnly, spotifyOnly } from './spotifyOnly';

function inApp() {
  const meta = document.createElement('meta');
  meta.name = 'brassy-desktop-player';
  meta.content = 'slimproto:00:00:00:00:00:00';
  document.head.append(meta);
}

function status(body: object) {
  return vi.fn(async () => new Response(JSON.stringify(body), { status: 200 }));
}

describe('loadSpotifyOnly', () => {
  afterEach(() => {
    spotifyOnly.value = false;
    vi.unstubAllGlobals();
    vi.useRealTimers();
    document.head.querySelectorAll('meta[name="brassy-desktop-player"]').forEach((m) => m.remove());
  });

  it('asks nothing in a browser', async () => {
    const fetch = status({ state: 'failed', spotifyOnly: true });
    vi.stubGlobal('fetch', fetch);
    await loadSpotifyOnly();
    expect(fetch).not.toHaveBeenCalled();
    expect(spotifyOnly.value).toBe(false);
  });

  it('is off once the app is connected', async () => {
    inApp();
    vi.stubGlobal('fetch', status({ state: 'connected' }));
    await loadSpotifyOnly();
    expect(spotifyOnly.value).toBe(false);
  });

  it('is on when chosen, and asks the app to look for the server again', async () => {
    inApp();
    vi.useFakeTimers();
    const fetch = status({ state: 'failed', spotifyOnly: true });
    vi.stubGlobal('fetch', fetch);
    await loadSpotifyOnly();
    expect(spotifyOnly.value).toBe(true);
    await vi.advanceTimersByTimeAsync(16_000);
    expect(fetch).toHaveBeenCalledWith(
      '/desktop/connect',
      expect.objectContaining({ method: 'POST' }),
    );
  });

  it('stops asking after five failed attempts', async () => {
    inApp();
    vi.useFakeTimers();
    const fetch = status({ state: 'failed', spotifyOnly: true });
    vi.stubGlobal('fetch', fetch);
    await loadSpotifyOnly();
    await vi.advanceTimersByTimeAsync(30 * 60_000);
    const posts = fetch.mock.calls.filter((c: unknown[]) => c[0] === '/desktop/connect');
    expect(posts).toHaveLength(5);
    const calls = fetch.mock.calls.length;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(fetch.mock.calls).toHaveLength(calls);
  });
});
