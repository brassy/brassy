import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useToastsStore } from '@/stores/toasts';
import StarButton from './StarButton.vue';

describe('StarButton', () => {
  afterEach(() => vi.unstubAllGlobals());

  function setup(status: number) {
    const fetch = vi.fn(() => Promise.resolve(new Response(null, { status })));
    vi.stubGlobal('fetch', fetch);
    const pinia = createPinia();
    setActivePinia(pinia);
    const wrapper = mount(StarButton, {
      props: { kind: 'album', id: 7, starred: false, label: 'Album One' },
      global: { plugins: [pinia, [VueQueryPlugin, { queryClient: new QueryClient() }]] },
    });
    return { wrapper, fetch };
  }

  it('stars and unstars', async () => {
    const { wrapper, fetch } = setup(204);
    const button = wrapper.get('button');
    expect(button.attributes('aria-label')).toBe('Add Album One to favourites');
    await button.trigger('click');
    await flushPromises();
    expect(fetch).toHaveBeenLastCalledWith(
      '/api/v1/albums/7/star',
      expect.objectContaining({ method: 'PUT' }),
    );
    expect(button.attributes('aria-pressed')).toBe('true');
    await button.trigger('click');
    await flushPromises();
    expect(fetch).toHaveBeenLastCalledWith(
      '/api/v1/albums/7/star',
      expect.objectContaining({ method: 'DELETE' }),
    );
    expect(button.attributes('aria-pressed')).toBe('false');
  });

  it('puts the heart back when the server refuses', async () => {
    const { wrapper } = setup(500);
    const button = wrapper.get('button');
    await button.trigger('click');
    await flushPromises();
    expect(button.attributes('aria-pressed')).toBe('false');
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual(['Could not add to favourites']);
  });
});
