import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useAuthStore } from '@/stores/auth';
import HomeView from './HomeView.vue';

function respond(body: unknown) {
  return Promise.resolve(new Response(JSON.stringify(body), { status: 200 }));
}

describe('HomeView', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('shows library stats and shelves', async () => {
    const album = {
      id: 1,
      title: 'Album One',
      albumArtist: 'Artist',
      compilation: false,
      trackCount: 3,
      discCount: 1,
      durationMs: 1,
      addedAt: 0,
    };
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) => {
        if (url.startsWith('/api/v1/library/stats'))
          return respond({
            tracks: 30,
            albums: 3,
            artists: 2,
            genres: 1,
            durationMs: 3_600_000,
            sizeBytes: 1,
            updateId: 1,
          });
        return respond({ items: [album] });
      }),
    );
    const wrapper = mount(HomeView, {
      global: {
        plugins: [createPinia(), [VueQueryPlugin, { queryClient: new QueryClient() }]],
        stubs: { RouterLink: RouterLinkStub },
      },
    });
    await flushPromises();
    expect(wrapper.get('[data-testid="stats"]').text()).toContain('3 albums');
    expect(wrapper.text()).toContain('Recently added');
    expect(wrapper.text()).toContain('Album One');
  });

  function mountEmpty(admin: boolean) {
    vi.stubGlobal(
      'fetch',
      vi.fn((url: string) =>
        url.startsWith('/api/v1/library/stats')
          ? respond({
              tracks: 0,
              albums: 0,
              artists: 0,
              genres: 0,
              durationMs: 0,
              sizeBytes: 0,
              updateId: 0,
            })
          : respond({ items: [] }),
      ),
    );
    const pinia = createPinia();
    setActivePinia(pinia);
    const auth = useAuthStore();
    auth.status = { enabled: true, user: { id: 1, username: 'u', admin } } as typeof auth.status;
    return mount(HomeView, {
      global: {
        plugins: [pinia, [VueQueryPlugin, { queryClient: new QueryClient() }]],
        stubs: { RouterLink: RouterLinkStub },
      },
    });
  }

  it('points an admin to Settings for an empty library', async () => {
    const wrapper = mountEmpty(true);
    await flushPromises();
    expect(wrapper.text()).toContain('Your library is empty');
    expect(wrapper.text()).toContain('Add a music folder in Settings');
    expect(wrapper.findComponent(RouterLinkStub).exists()).toBe(true);
  });

  it('tells a plain user to ask an admin for an empty library', async () => {
    const wrapper = mountEmpty(false);
    await flushPromises();
    expect(wrapper.text()).toContain('Ask an admin to add a music folder.');
    expect(wrapper.text()).not.toContain('Settings');
    expect(wrapper.findComponent(RouterLinkStub).exists()).toBe(false);
  });
});
