import { flushPromises, mount } from '@vue/test-utils';
import { createPinia, setActivePinia } from 'pinia';
import { afterEach, describe, expect, it, vi } from 'vite-plus/test';
import { useToastsStore } from '@/stores/toasts';
import CopyButton from './CopyButton.vue';

describe('CopyButton', () => {
  afterEach(() => vi.restoreAllMocks());

  function setup() {
    const pinia = createPinia();
    setActivePinia(pinia);
    return mount(CopyButton, {
      props: { text: '/path/to/Album.zip', label: 'path' },
      global: { plugins: [pinia] },
    });
  }

  it('copies without the Clipboard API, as on plain http', async () => {
    let copied = '';
    document.execCommand = vi.fn(() => {
      copied = (document.activeElement as HTMLTextAreaElement | null)?.value ?? '';
      return true;
    });
    const w = setup();
    await w.get('button').trigger('click');
    await flushPromises();
    expect(document.execCommand).toHaveBeenCalledWith('copy');
    expect(copied).toBe('/path/to/Album.zip');
    expect(w.get('button').attributes('aria-label')).toBe('path copied');
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('says so when copying fails', async () => {
    document.execCommand = vi.fn(() => false);
    const w = setup();
    await w.get('button').trigger('click');
    await flushPromises();
    expect(useToastsStore().toasts.map((t) => t.message)).toEqual([
      'Could not copy to the clipboard',
    ]);
    expect(w.get('button').attributes('aria-label')).toBe('Copy path');
  });
});
