import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { describe, expect, it, vi } from 'vite-plus/test';
import type { Credential } from '@/api/types';
import CredentialList from './CredentialList.vue';

describe('CredentialList', () => {
  it('shows a new secret once, and lists the credential without it', async () => {
    const stored: Credential[] = [];
    const create = vi.fn(async (name: string) => {
      const c = { id: 1, name, createdAt: 0, lastUsedAt: null };
      stored.push(c);
      return { ...c, secret: 'sekrit-value' };
    });
    const w = mount(CredentialList, {
      props: {
        queryKey: 'tokens',
        noun: 'API token',
        placeholder: 'name',
        list: async () => ({ items: [...stored] }),
        create,
        remove: async () => {},
      },
      global: {
        plugins: [createPinia(), [VueQueryPlugin, { queryClient: new QueryClient() }]],
      },
    });
    await flushPromises();
    expect(w.text()).toContain('None yet.');

    await w.find('input').setValue('backup');
    await w.find('form').trigger('submit');
    await flushPromises();
    expect(create).toHaveBeenCalledWith('backup');
    expect(w.text()).toContain('sekrit-value');
    expect(w.text()).toContain('it will not be shown again');
    expect(w.findAll('li')).toHaveLength(1);
    expect(w.find('li').text()).not.toContain('sekrit-value');
  });
});
