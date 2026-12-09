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
});

function setup(failPut = false) {
  const fetchMock = vi.fn((_url: string, init?: RequestInit) =>
    Promise.resolve(
      init?.method === 'PUT' && failPut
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
    props: { uri, name: 'Mix', description: 'Old', isPublic: false },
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
  return { wrapper, field, save, type, puts, invalidate, queryClient };
}

describe('SpotifyPlaylistEditDialog', () => {
  it('starts from the current values and cannot save until something changes', () => {
    const { field, save } = setup();
    expect(field<HTMLInputElement>('spotify-playlist-name').value).toBe('Mix');
    expect(field<HTMLTextAreaElement>('spotify-playlist-description').value).toBe('Old');
    expect(field<HTMLInputElement>('spotify-playlist-public').checked).toBe(false);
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

  it('sends a trimmed name and a changed visibility together', async () => {
    const { field, type, save, puts } = setup();
    await type('spotify-playlist-name', '  Better mix ');
    const toggle = field<HTMLInputElement>('spotify-playlist-public');
    toggle.checked = true;
    toggle.dispatchEvent(new Event('change'));
    await flushPromises();
    save().click();
    await flushPromises();
    expect(puts()).toEqual([
      [`/desktop/spotify/playlists/${id}`, { name: 'Better mix', public: true }],
    ]);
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
});
