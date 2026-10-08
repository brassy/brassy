import { flushPromises, mount } from '@vue/test-utils';
import { afterEach, describe, expect, it, vi } from 'vitest';
import HomeView from './HomeView.vue';

describe('HomeView', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('shows the server health', async () => {
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, status: 200 }));
    const wrapper = mount(HomeView);
    await flushPromises();
    expect(wrapper.get('[data-testid="health"]').text()).toBe('server is up');
  });
});
