import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import AddToPlaylistDialog from './AddToPlaylistDialog.vue';

const summary = (id: number, name: string, readOnly = false) => ({
  id,
  name,
  readOnly,
  trackCount: 2,
  durationMs: 1,
  createdAt: 0,
  updatedAt: 0,
});

function respond(body: unknown, status = 200) {
  return Promise.resolve(new Response(JSON.stringify(body), { status }));
}

describe('AddToPlaylistDialog', () => {
  afterEach(() => vi.unstubAllGlobals());

  function setup(source: Record<string, unknown>) {
    const fetch = vi.fn((url: string, init?: RequestInit) => {
      if (url === '/api/v1/playlists' && (!init || init.method === 'GET'))
        return respond({
          items: [summary(1, 'Mine'), summary(2, 'Imported', true), summary(3, 'Other')],
        });
      return respond({ ...summary(9, 'Result'), tracks: [] }, init?.method === 'POST' ? 201 : 200);
    });
    vi.stubGlobal('fetch', fetch);
    const wrapper = mount(AddToPlaylistDialog, {
      props: { source, label: 'Album One' } as never,
      global: { plugins: [createPinia(), [VueQueryPlugin, { queryClient: new QueryClient() }]] },
      attachTo: document.body,
    });
    // The request that changed something; the playlist list is reloaded after it.
    const post = () => fetch.mock.calls.find(([, init]) => init?.method === 'POST')!;
    return { wrapper, post };
  }

  it('offers editable playlists other than the source and adds to one', async () => {
    const { wrapper, post } = setup({ playlistId: 3 });
    await flushPromises();
    const names = wrapper.findAll('li').map((li) => li.text());
    expect(names).toEqual([expect.stringContaining('Mine')]);

    await wrapper.get('li button').trigger('click');
    await flushPromises();
    const [url, init] = post();
    expect(url).toBe('/api/v1/playlists/1/items');
    expect(JSON.parse(String(init?.body))).toEqual({ playlistId: 3 });
    expect(wrapper.emitted('close')).toHaveLength(1);
    wrapper.unmount();
  });

  it('creates a new playlist with the source', async () => {
    const { wrapper, post } = setup({ albumId: 7 });
    await flushPromises();
    await wrapper.get('input').setValue('  Road trip ');
    await wrapper.get('form').trigger('submit');
    await flushPromises();
    const [url, init] = post();
    expect(url).toBe('/api/v1/playlists');
    expect(JSON.parse(String(init?.body))).toEqual({ name: 'Road trip', albumId: 7 });
    expect(wrapper.emitted('close')).toHaveLength(1);
    wrapper.unmount();
  });
});
