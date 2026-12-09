import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useToastsStore } from '@/stores/toasts';
import SpotifyPlaylistEditDialog from './SpotifyPlaylistEditDialog.vue';

const id = '0000000000000000000009';
const uri = `spotify:playlist:${id}`;

let wrapper: VueWrapper | undefined;

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
  document.body.innerHTML = '';
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function setup(failPut = false, failCover = false) {
  const fetchMock = vi.fn((url: string, init?: RequestInit) =>
    Promise.resolve(
      init?.method === 'PUT' && (failCover ? url.endsWith('/image') : failPut)
        ? new Response('Spotify is down', { status: 502 })
        : new Response(null, { status: 204 }),
    ),
  );
  vi.stubGlobal('fetch', fetchMock);
  const pinia = createPinia();
  setActivePinia(pinia);
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries');
  wrapper = mount(SpotifyPlaylistEditDialog, {
    props: { uri, name: 'Mix', description: 'Old' },
    attachTo: document.body,
    global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
  });
  // The dialog is teleported to the body, outside the wrapper's element.
  const field = <T extends HTMLElement>(testid: string) =>
    document.body.querySelector<T>(`[data-testid="${testid}"]`)!;
  const save = () => field<HTMLButtonElement>('spotify-playlist-save');
  const type = async (testid: string, value: string) => {
    const el = field<HTMLInputElement>(testid);
    el.value = value;
    el.dispatchEvent(new Event('input'));
    await flushPromises();
  };
  const puts = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init?.method === 'PUT')
      .map(([url, init]) => [url, JSON.parse(init!.body as string)]);
  // Picks a file in the cover input, as the browser does after the picker.
  const pick = async (file?: File) => {
    const input = field<HTMLInputElement>('spotify-playlist-cover');
    Object.defineProperty(input, 'files', { value: file ? [file] : [], configurable: true });
    input.dispatchEvent(new Event('change'));
    // The shrink reads blobs with FileReader, which finishes on timers.
    await new Promise((r) => setTimeout(r, 150));
    await flushPromises();
  };
  return { wrapper, field, save, type, puts, pick, invalidate, queryClient };
}

// A canvas that encodes to a Blob of the size sizeFor(canvas width, quality) bytes.
function stubImage(sizeFor: (width: number, quality: number) => number, width = 2000) {
  const close = vi.fn();
  vi.stubGlobal(
    'createImageBitmap',
    vi.fn(() => Promise.resolve({ width, height: width, close })),
  );
  const sizes: number[] = [];
  vi.spyOn(HTMLCanvasElement.prototype, 'getContext').mockReturnValue({
    drawImage: vi.fn(),
  } as unknown as CanvasRenderingContext2D);
  vi.spyOn(HTMLCanvasElement.prototype, 'toBlob').mockImplementation(function (
    this: HTMLCanvasElement,
    cb: BlobCallback,
    _type?: string,
    quality?: unknown,
  ) {
    const bytes = sizeFor(this.width, Number(quality));
    sizes.push(bytes);
    cb(new Blob([new Uint8Array(bytes)], { type: 'image/jpeg' }));
  } as HTMLCanvasElement['toBlob']);
  return { sizes, close };
}

const coverFile = () => new File(['x'], 'cover.png', { type: 'image/png' });

describe('SpotifyPlaylistEditDialog', () => {
  it('starts from the current values and cannot save until something changes', () => {
    const { field, save } = setup();
    expect(field<HTMLInputElement>('spotify-playlist-name').value).toBe('Mix');
    expect(field<HTMLTextAreaElement>('spotify-playlist-description').value).toBe('Old');
    expect(save().disabled).toBe(true);
  });

  it('sends only the changed field, closes, toasts and refreshes the playlist and the list', async () => {
    const { wrapper, type, save, puts, invalidate, queryClient } = setup();
    queryClient.setQueryData(['spotify-context', `spotify:user:someone:playlist:${id}`], {});
    queryClient.setQueryData(['spotify-context', 'spotify:playlist:0000000000000000000008'], {});
    await type('spotify-playlist-description', 'New words');
    expect(save().disabled).toBe(false);
    save().click();
    await flushPromises();
    expect(puts()).toEqual([[`/desktop/spotify/playlists/${id}`, { description: 'New words' }]]);
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Playlist updated']);
    expect(invalidate).toHaveBeenCalledWith({ queryKey: ['spotify-playlists'] });
    // The playlist's context, also under its legacy URI; another playlist's stays.
    const stale = (uri: string) =>
      queryClient.getQueryState(['spotify-context', uri])?.isInvalidated;
    expect(stale(`spotify:user:someone:playlist:${id}`)).toBe(true);
    expect(stale('spotify:playlist:0000000000000000000008')).toBe(false);
  });

  it('sends a trimmed name', async () => {
    const { type, save, puts } = setup();
    await type('spotify-playlist-name', '  Better mix ');
    save().click();
    await flushPromises();
    expect(puts()).toEqual([[`/desktop/spotify/playlists/${id}`, { name: 'Better mix' }]]);
  });

  it('rejects an empty name and one over 100 characters', async () => {
    const { type, save, puts } = setup();
    await type('spotify-playlist-name', '   ');
    expect(save().disabled).toBe(true);
    await type('spotify-playlist-name', 'a'.repeat(101));
    expect(save().disabled).toBe(true);
    expect(document.body.textContent).toContain('at most 100 characters');
    await type('spotify-playlist-name', 'a'.repeat(100));
    expect(save().disabled).toBe(false);
    expect(puts()).toEqual([]);
  });

  it('keeps the dialog open and toasts the error when Spotify refuses', async () => {
    const { wrapper, type, save } = setup(true);
    await type('spotify-playlist-name', 'Other');
    save().click();
    await flushPromises();
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(save().disabled).toBe(false);
    expect(useToastsStore().toasts).toMatchObject([{ message: 'Spotify is down', kind: 'error' }]);
  });

  it('shrinks a picked image under 256 KB of base64 and posts only the cover', async () => {
    // 150 KB of JPEG is 200,000 characters of base64; the first two tries are too large.
    const { sizes, close } = stubImage((width, q) => (width === 640 && q > 0.6 ? 300000 : 150000));
    const { field, save, pick, puts, wrapper } = setup();
    expect(save().disabled).toBe(true);
    await pick(coverFile());
    expect(sizes).toEqual([300000, 300000, 150000]);
    expect(close).toHaveBeenCalled();
    expect(field('spotify-playlist-cover-preview')).not.toBeNull();
    expect(save().disabled).toBe(false);
    save().click();
    await flushPromises();
    const calls = puts();
    expect(calls).toHaveLength(1);
    const [url, body] = calls[0] as [string, { jpegBase64: string }];
    expect(url).toBe(`/desktop/spotify/playlists/${id}/image`);
    expect(body.jpegBase64.length).toBeLessThanOrEqual(262144);
    expect(atob(body.jpegBase64)).toHaveLength(150000);
    expect(wrapper.emitted('close')).toHaveLength(1);
    expect(useToastsStore().toasts).toHaveLength(1);
  });

  it('toasts once for a text change and a cover, sending the text first', async () => {
    stubImage(() => 1000);
    const { type, pick, save, puts } = setup();
    await type('spotify-playlist-name', 'Other');
    await pick(coverFile());
    save().click();
    await flushPromises();
    expect(puts().map(([url]) => url)).toEqual([
      `/desktop/spotify/playlists/${id}`,
      `/desktop/spotify/playlists/${id}/image`,
    ]);
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      'Playlist updated. Spotify can take a moment to show the cover.',
    ]);
  });

  it('keeps the dialog open with the cover error and retries only the cover', async () => {
    stubImage(() => 1000);
    const { wrapper, type, pick, save, puts } = setup(false, true);
    await type('spotify-playlist-name', 'Other');
    await pick(coverFile());
    save().click();
    await flushPromises();
    expect(wrapper.emitted('close')).toBeUndefined();
    expect(document.body.textContent).toContain('Spotify is down');
    expect(useToastsStore().toasts).toEqual([]);
    expect(save().disabled).toBe(false);
    save().click();
    await flushPromises();
    expect(puts().map(([url]) => url)).toEqual([
      `/desktop/spotify/playlists/${id}`,
      `/desktop/spotify/playlists/${id}/image`,
      `/desktop/spotify/playlists/${id}/image`,
    ]);
  });

  it('steps down to a smaller picture when the quality ladder is not enough', async () => {
    const widths: number[] = [];
    stubImage((width) => {
      widths.push(width);
      return width > 320 ? 300000 : 1000;
    });
    const { save, pick } = setup();
    await pick(coverFile());
    // Three qualities at each of 640 and 480, then the first at 320 fits.
    expect(widths).toEqual([640, 640, 640, 480, 480, 480, 320]);
    expect(save().disabled).toBe(false);
  });

  it('shows an unreadable file and sends nothing', async () => {
    vi.stubGlobal(
      'createImageBitmap',
      vi.fn(() => Promise.reject(new Error('bad'))),
    );
    const { save, pick, puts } = setup();
    await pick(coverFile());
    expect(document.body.textContent).toContain('could not be read as an image');
    expect(save().disabled).toBe(true);
    expect(puts()).toEqual([]);
  });

  it('shows an error for an image that cannot be shrunk enough', async () => {
    stubImage(() => 400000);
    const { save, pick, puts } = setup();
    await pick(coverFile());
    expect(document.body.textContent).toContain('too large');
    expect(save().disabled).toBe(true);
    expect(puts()).toEqual([]);
  });

  it('sends nothing when the picker is cancelled', async () => {
    const { save, pick, puts } = setup();
    await pick();
    expect(save().disabled).toBe(true);
    expect(puts()).toEqual([]);
  });
});
