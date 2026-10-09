import { mount } from '@vue/test-utils';
import { describe, expect, it } from 'vite-plus/test';
import SelectMenu from './SelectMenu.vue';

const options = [
  { value: '', label: 'All' },
  { value: 'lossless', label: 'Lossless' },
  { value: 'hires', label: 'Hi-res' },
];

function setup(modelValue = '', clearable = true) {
  const w = mount(SelectMenu, {
    attachTo: document.body,
    props: {
      label: 'Quality',
      options,
      clearable,
      modelValue,
      // Act like v-model, so the component sees its own updates.
      'onUpdate:modelValue': (v: string) => w.setProps({ modelValue: v }),
    },
  });
  return w;
}

describe('SelectMenu', () => {
  it('opens on click and picks an option', async () => {
    const w = setup();
    const trigger = w.get('[role="combobox"]');
    expect(trigger.attributes('aria-label')).toBe('Quality: All');
    await trigger.trigger('click');
    expect(trigger.attributes('aria-expanded')).toBe('true');
    await w.findAll('[role="option"]')[2]!.trigger('click');
    expect(w.emitted('update:modelValue')).toEqual([['hires']]);
    expect(w.find('[role="listbox"]').exists()).toBe(false);
    w.unmount();
  });

  it('supports arrow keys, typeahead and Escape', async () => {
    const w = setup();
    const trigger = w.get('[role="combobox"]');
    await trigger.trigger('keydown', { key: 'ArrowDown' });
    expect(trigger.attributes('aria-activedescendant')).toMatch(/-0$/);
    await trigger.trigger('keydown', { key: 'ArrowDown' });
    await trigger.trigger('keydown', { key: 'Enter' });
    expect(w.emitted('update:modelValue')).toEqual([['lossless']]);

    await trigger.trigger('keydown', { key: 'ArrowDown' });
    await trigger.trigger('keydown', { key: 'h' });
    expect(trigger.attributes('aria-activedescendant')).toMatch(/-2$/);
    await trigger.trigger('keydown', { key: 'Escape' });
    expect(trigger.attributes('aria-expanded')).toBe('false');
    expect(w.emitted('update:modelValue')).toHaveLength(1);
    w.unmount();
  });

  it('shows a clear button only when a clearable filter is set', async () => {
    const w = setup('hires');
    const clear = w.get('[aria-label="Clear quality filter"]');
    await clear.trigger('click');
    expect(w.emitted('update:modelValue')).toEqual([['']]);
    expect(w.find('[aria-label="Clear quality filter"]').exists()).toBe(false);
    w.unmount();

    const sort = setup('hires', false);
    expect(sort.find('[aria-label="Clear quality filter"]').exists()).toBe(false);
    sort.unmount();
  });
});
