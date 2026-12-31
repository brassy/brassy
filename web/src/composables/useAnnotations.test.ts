import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { createApp } from 'vue';
import { api } from '@/api/client';
import { useAnnotations } from './useAnnotations';

afterEach(() => vi.restoreAllMocks());

describe('useAnnotations', () => {
  it.each([
    [
      'starring',
      'setStarred',
      (a: ReturnType<typeof useAnnotations>) => a.setStarred('track', 1, true),
    ],
    ['rating', 'setRating', (a: ReturnType<typeof useAnnotations>) => a.setRating('track', 1, 4)],
  ] as const)(
    'refetches the library after %s, not the queue or Spotify',
    async (_, call, change) => {
      vi.spyOn(api, call).mockResolvedValue(undefined);
      const pinia = createPinia();
      setActivePinia(pinia);
      const queryClient = new QueryClient();
      const app = createApp({}).use(pinia).use(VueQueryPlugin, { queryClient });
      const keys = [['albums'], ['queue', 'dev'], ['spotify-recent'], ['spotify-playlists']];
      for (const k of keys) queryClient.setQueryData(k, 1);

      expect(await change(app.runWithContext(() => useAnnotations()))).toBe(true);

      const invalidated = keys.filter((k) => queryClient.getQueryState(k)?.isInvalidated);
      expect(invalidated).toEqual([['albums']]);
    },
  );
});
