import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { api } from '@/api/client';
import MusicFoldersSettings from './MusicFoldersSettings.vue';

afterEach(() => vi.restoreAllMocks());

describe('MusicFoldersSettings', () => {
  it('refetches the library after switching a folder, not the queue or Spotify', async () => {
    const settings = vi.spyOn(api, 'settings').mockResolvedValue({
      musicDirs: [{ id: 3, path: '/path/to/music', enabled: true, available: true }],
    } as never);
    const setRootEnabled = vi.spyOn(api, 'setRootEnabled').mockResolvedValue({} as never);
    const pinia = createPinia();
    setActivePinia(pinia);
    const queryClient = new QueryClient();
    const keys = [['albums'], ['queue', 'dev'], ['spotify-recent'], ['spotify-playlists']];
    for (const k of keys) queryClient.setQueryData(k, 1);
    const wrapper = mount(MusicFoldersSettings, {
      global: { plugins: [pinia, [VueQueryPlugin, { queryClient }]] },
    });
    await flushPromises();
    expect(settings).toHaveBeenCalledTimes(1);

    await wrapper.get('[role="switch"]').trigger('click');
    await flushPromises();

    expect(setRootEnabled).toHaveBeenCalledWith(3, false);
    expect(settings).toHaveBeenCalledTimes(2);
    const invalidated = keys.filter((k) => queryClient.getQueryState(k)?.isInvalidated);
    expect(invalidated).toEqual([['albums']]);
  });
});
