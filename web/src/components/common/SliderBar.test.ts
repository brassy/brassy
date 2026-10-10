import { mount } from '@vue/test-utils';
import { describe, expect, it } from 'vite-plus/test';
import { formatDuration } from '@/lib/format';
import SliderBar from './SliderBar.vue';

function setup(props: Record<string, unknown> = {}) {
  const w = mount(SliderBar, {
    props: { value: 60_000, max: 240_000, label: 'Seek', format: formatDuration, ...props },
  });
  // happy-dom does no layout: the bar is 200 px wide, starting at x = 100.
  w.element.getBoundingClientRect = () =>
    ({ left: 100, width: 200, top: 0, height: 16 }) as DOMRect;
  return w;
}

describe('SliderBar', () => {
  it('shows where a click would land while hovering', async () => {
    const w = setup();
    expect(w.find('[data-testid="slider-tooltip"]').exists()).toBe(false);
    await w.trigger('pointermove', { clientX: 250 }); // three quarters along
    const tip = w.get('[data-testid="slider-tooltip"]');
    expect(tip.text()).toBe('3:00');
    expect(tip.attributes('style')).toContain('left: 75%');
    expect(w.get('[data-testid="slider-hover"]').attributes('style')).toContain('width: 75%');
    await w.trigger('pointermove', { clientX: 50 }); // past the start
    expect(w.get('[data-testid="slider-tooltip"]').text()).toBe('0:00');
    await w.trigger('pointerleave');
    expect(w.find('[data-testid="slider-tooltip"]').exists()).toBe(false);
  });

  it('follows the value while dragging', async () => {
    const w = setup();
    const input = w.get('input');
    (input.element as HTMLInputElement).value = '30000';
    await input.trigger('input');
    expect(w.get('[data-testid="slider-tooltip"]').text()).toBe('0:30');
    expect(w.emitted('preview')).toEqual([[30000]]);
  });

  it('stays quiet when disabled or without a formatter', async () => {
    const disabled = setup({ disabled: true });
    await disabled.trigger('pointermove', { clientX: 250 });
    expect(disabled.find('[data-testid="slider-tooltip"]').exists()).toBe(false);
    const plain = setup({ format: undefined });
    await plain.trigger('pointermove', { clientX: 250 });
    expect(plain.find('[data-testid="slider-tooltip"]').exists()).toBe(false);
  });
});
