import { mount, type VueWrapper } from '@vue/test-utils';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';
import { defineComponent, ref } from 'vue';
import SelectMenu from '@/components/common/SelectMenu.vue';
import { useKeyboard } from './useKeyboard';

const source = vi.hoisted(() => ({ disabled: false, toggle: vi.fn() }));
vi.mock('./useNowPlayingSource', () => ({
  useNowPlayingSource: () => ({
    state: {
      get value() {
        return { disabled: source.disabled, positionMs: 0 };
      },
    },
    toggle: source.toggle,
  }),
}));
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }));

const Page = defineComponent({
  components: { SelectMenu },
  setup() {
    useKeyboard();
    return { model: ref('a'), options: [{ value: 'a', label: 'A' }] };
  },
  template: `<div>
    <input />
    <button id="button">Button</button>
    <details><summary>Summary</summary></details>
    <a href="#there">Link</a>
    <SelectMenu v-model="model" label="Sort" :options="options" />
  </div>`,
});

let wrapper: VueWrapper;
beforeEach(() => {
  source.disabled = false;
  source.toggle.mockReset();
  wrapper = mount(Page, { attachTo: document.body });
});
afterEach(() => wrapper.unmount());

const find = (selector: string) => wrapper.find<HTMLElement>(selector).element;

/** Sends a key to el and tells whether the browser would still act on it. */
function key(el: Element, k: string): boolean {
  return el.dispatchEvent(
    new KeyboardEvent('keydown', { key: k, bubbles: true, cancelable: true }),
  );
}
function tabTo(selector: string): HTMLElement {
  key(document.body, 'Tab');
  const el = find(selector);
  el.focus();
  return el;
}
function click(selector: string): HTMLElement {
  const el = find(selector);
  el.dispatchEvent(new PointerEvent('pointerdown', { bubbles: true }));
  el.focus();
  return el;
}

describe('useKeyboard: space', () => {
  it('leaves it to a text field', () => {
    expect(key(tabTo('input'), ' ')).toBe(true);
    expect(source.toggle).not.toHaveBeenCalled();
  });

  it.each(['#button', 'summary'])('leaves it to %s, reached with Tab', (selector) => {
    expect(key(tabTo(selector), ' ')).toBe(true);
    expect(source.toggle).not.toHaveBeenCalled();
  });

  it('leaves it to a tabbed button while playback is unavailable', () => {
    source.disabled = true;
    expect(key(tabTo('#button'), ' ')).toBe(true);
  });

  it('plays and pauses on a link', () => {
    expect(key(tabTo('a'), ' ')).toBe(false);
    expect(source.toggle).toHaveBeenCalledOnce();
  });

  it('plays and pauses on a clicked button, also one tabbed to before', () => {
    tabTo('#button');
    expect(key(click('#button'), ' ')).toBe(false);
    expect(source.toggle).toHaveBeenCalledOnce();
  });

  it('does nothing more once a menu has handled it', async () => {
    const trigger = click('[role="combobox"]');
    await wrapper.find('[role="combobox"]').trigger('click');
    key(trigger, ' ');
    expect(source.toggle).not.toHaveBeenCalled();
  });

  it('plays and pauses with nothing focused', () => {
    expect(key(document.body, ' ')).toBe(false);
    expect(source.toggle).toHaveBeenCalledOnce();
  });

  it('does nothing while playback is unavailable', () => {
    source.disabled = true;
    expect(key(document.body, ' ')).toBe(false);
    expect(source.toggle).not.toHaveBeenCalled();
  });
});
