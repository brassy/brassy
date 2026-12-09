import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import type { SpotifyPlaylistSummary, SpotifyState } from '@/api/types';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';
import SpotifyAddToPlaylistDialog from './SpotifyAddToPlaylistDialog.vue';

const trackUri = 'spotify:track:0000000000000000000001';
const accountId = 'user-1';

function playlist(n: number, patch: Partial<SpotifyPlaylistSummary> = {}): SpotifyPlaylistSummary {
  const id = String(n).padStart(22, '0');
  return {
    uri: `spotify:playlist:${id}`,
    name: `List ${n}`,
    coverUrl: '',
    owner: 'Listener',
    ownerId: accountId,
    spotifyOwned: false,
    collaborative: false,
    writable: true,
    total: n,
    url: `https://open.spotify.com/playlist/${id}`,
    ...patch,
  };
}

const firstPage = [
  playlist(1),
  playlist(2, { ownerId: 'user-2', owner: 'Other', writable: false }),
  playlist(3, { ownerId: 'user-2', owner: 'Other', collaborative: true }),
];

function state(): SpotifyState {
  return {
    soloist: { mode: 'off', state: 'off', deviceName: 'Test Mac', remote: false, snapshot: null },
    account: {
      configured: true,
      connected: true,
      user: 'Listener',
      id: accountId,
      error: '',
      redirectUri: 'http://127.0.0.1:8321/desktop/spotify/callback',
      reconnect: false,
    },
    player: null,
    devices: [],
  };
}

let wrapper: VueWrapper | undefined;

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
});

/** fail names a "METHOD path" that answers 409. */
function setup(opts: { fail?: string; more?: boolean } = {}) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) => {
    const method = init?.method ?? 'GET';
    if (`${method} ${url}` === opts.fail) {
      return Promise.resolve(new Response('Reconnect Spotify to allow this', { status: 409 }));
    }
    if (method === 'GET' && url.startsWith('/desktop/spotify/playlists')) {
      const page = url.includes('offset=20')
        ? { items: [playlist(21)], total: 4, hasMore: false, next: 0 }
        : { items: firstPage, total: 4, hasMore: !!opts.more, next: 20 };
      return Promise.resolve(new Response(JSON.stringify(page)));
    }
    if (method === 'POST' && url === '/desktop/spotify/playlists') {
      const made = { uri: 'spotify:playlist:0000000000000000000099', name: 'Fresh' };
      return Promise.resolve(new Response(JSON.stringify(made), { status: 201 }));
    }
    return Promise.resolve(new Response(null, { status: 204 }));
  });
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  useSpotifyStore().state = state();
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries');
  wrapper = mount(SpotifyAddToPlaylistDialog, {
    props: { uri: trackUri, label: 'Sine 1' },
    attachTo: document.body,
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
  });
  const posts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'POST')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  // The dialog is teleported to the body, outside the wrapper's element.
  const rows = () => [...document.body.querySelectorAll<HTMLButtonElement>('li button')];
  return { wrapper, fetchMock, posts, rows, invalidate, queryClient };
}

/** The texts of a playlist row: its name, and its track count when shown. */
const spans = (b: HTMLElement) => [...b.querySelectorAll('span')].map((s) => s.textContent);

const messages = () => useToastsStore().toasts.map((t) => [t.message, t.kind]);

async function createNamed(name: string) {
  const input = document.body.querySelector<HTMLInputElement>(
    'input[aria-label="New playlist name"]',
  )!;
  input.value = name;
  input.dispatchEvent(new Event('input'));
  await flushPromises();
  input.form!.dispatchEvent(new Event('submit'));
  await flushPromises();
}

describe('SpotifyAddToPlaylistDialog', () => {
  it('lists only writable playlists, with the count of the account own ones', async () => {
    const { rows } = setup();
    await flushPromises();
    expect(rows().map(spans)).toEqual([['List 1', '1'], ['List 3']]);
  });

  it('adds the track to the chosen playlist, toasts and refreshes it', async () => {
    const { wrapper, posts, rows, invalidate, queryClient } = setup();
    const contexts = [
      'spotify:playlist:0000000000000000000003',
      'spotify:user:someone:playlist:0000000000000000000003',
      'spotify:playlist:0000000000000000000001',
    ];
    for (const uri of contexts) queryClient.setQueryData(['spotify-context', uri], {});
    await flushPromises();
    rows()[1]!.click();
    await flushPromises();
    expect(posts()).toEqual([
      ['/desktop/spotify/playlists/0000000000000000000003/items', { uris: [trackUri] }],
    ]);
    expect(messages()).toEqual([['Added to List 3', 'info']]);
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['spotify-playlists'] });
    const invalidated = contexts.map(
      (uri) => queryClient.getQueryState(['spotify-context', uri])?.isInvalidated,
    );
    expect(invalidated).toEqual([true, true, false]);
  });

  it('keeps the dialog open and toasts a failed add', async () => {
    const { wrapper, rows } = setup({
      fail: 'POST /desktop/spotify/playlists/0000000000000000000001/items',
    });
    await flushPromises();
    rows()[0]!.click();
    await flushPromises();
    expect(messages()).toEqual([['Reconnect Spotify to allow this', 'error']]);
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(rows()[0]!.disabled).toBe(false);
  });

  it('creates a private playlist, then adds the track to it', async () => {
    const { wrapper, posts, fetchMock, invalidate } = setup();
    await flushPromises();
    await createNamed('  Fresh  ');
    expect(posts()).toEqual([
      ['/desktop/spotify/playlists', { name: 'Fresh', public: false }],
      ['/desktop/spotify/playlists/0000000000000000000099/items', { uris: [trackUri] }],
    ]);
    expect(messages()).toEqual([['Added to Fresh', 'info']]);
    expect(wrapper.emitted('close')).toHaveLength(1);
    // The list is refreshed once the playlist holds the track, not between the two calls.
    const add = fetchMock.mock.calls.findIndex(([url]) => url.endsWith('/items'));
    const refreshed = invalidate.mock.calls.findIndex(
      ([f]) => JSON.stringify(f) === '{"queryKey":["spotify-playlists"]}',
    );
    expect(invalidate.mock.invocationCallOrder[refreshed]).toBeGreaterThan(
      fetchMock.mock.invocationCallOrder[add]!,
    );
  });

  it('keeps the name when the playlist could not be made', async () => {
    const { wrapper, posts } = setup({ fail: 'POST /desktop/spotify/playlists' });
    await flushPromises();
    await createNamed('Fresh');
    expect(posts()).toHaveLength(1);
    expect(messages()).toEqual([['Reconnect Spotify to allow this', 'error']]);
    expect(wrapper.emitted('close')).toBeUndefined();
    const input = document.body.querySelector<HTMLInputElement>('input')!;
    expect(input.value).toBe('Fresh');
  });

  it('says a playlist was made when adding to it failed, and lists it first', async () => {
    const opts: { fail?: string } = {
      fail: 'POST /desktop/spotify/playlists/0000000000000000000099/items',
    };
    const { wrapper, invalidate, posts, rows } = setup(opts);
    await flushPromises();
    await createNamed('Fresh');
    expect(messages()).toEqual([
      ['Created Fresh, but adding to it failed: Reconnect Spotify to allow this', 'error'],
    ]);
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(document.body.querySelector<HTMLInputElement>('input')!.value).toBe('');
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['spotify-playlists'] });
    // The refetched pages do not hold it, so the dialog lists it itself.
    expect(rows().map(spans)).toEqual([['Fresh', '0'], ['List 1', '1'], ['List 3']]);

    opts.fail = undefined;
    rows()[0]!.click();
    await flushPromises();
    expect(posts().at(-1)).toEqual([
      '/desktop/spotify/playlists/0000000000000000000099/items',
      { uris: [trackUri] },
    ]);
    expect(posts().filter(([url]) => url === '/desktop/spotify/playlists')).toHaveLength(1);
    expect(wrapper.emitted('close')).toHaveLength(1);
  });

  it('toasts a failed Show more', async () => {
    const { rows } = setup({ more: true, fail: 'GET /desktop/spotify/playlists?offset=20' });
    await flushPromises();
    document.body
      .querySelector<HTMLButtonElement>('[data-testid="spotify-playlists-more"]')!
      .click();
    await flushPromises();
    expect(messages()).toEqual([['Reconnect Spotify to allow this', 'error']]);
    expect(rows().map(spans)).toEqual([['List 1', '1'], ['List 3']]);
  });

  it('fetches the next 20 playlists on Show more', async () => {
    const { fetchMock, rows } = setup({ more: true });
    await flushPromises();
    document.body
      .querySelector<HTMLButtonElement>('[data-testid="spotify-playlists-more"]')!
      .click();
    await flushPromises();
    expect(fetchMock.mock.calls.map(([u]) => u)).toContain('/desktop/spotify/playlists?offset=20');
    expect(rows().map(spans)).toEqual([['List 1', '1'], ['List 3'], ['List 21', '21']]);
    expect(document.body.querySelector('[data-testid="spotify-playlists-more"]')).toBeNull();
  });
});
