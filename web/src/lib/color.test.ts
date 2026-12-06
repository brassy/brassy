import { describe, expect, it } from 'vite-plus/test';
import { accentFrom } from './color';

function lum(rgb: string | null): number {
  const m = rgb?.match(/^rgb\((\d+) (\d+) (\d+)\)$/);
  if (!m) throw new Error(`not an rgb colour: ${rgb}`);
  return (0.2126 * +m[1]! + 0.7152 * +m[2]! + 0.0722 * +m[3]!) / 255;
}

describe('accentFrom', () => {
  it('rejects a bad hex', () => {
    expect(accentFrom('bogus', true)).toBeNull();
    expect(accentFrom(undefined, false)).toBeNull();
  });

  it('gives the default accent for colourless covers', () => {
    for (const hex of ['#ffffff', '#f5f5f5', '#808080']) {
      expect(accentFrom(hex, true)).toBeNull();
      expect(accentFrom(hex, false)).toBeNull();
    }
  });

  it('pulls a pale colour down on the dark theme', () => {
    expect(lum(accentFrom('#fff5e0', true))).toBeLessThanOrEqual(0.73);
    expect(lum(accentFrom('#ffe4ec', true))).toBeLessThanOrEqual(0.73);
  });

  it('lifts a deep colour on the dark theme', () => {
    expect(lum(accentFrom('#1a0033', true))).toBeGreaterThanOrEqual(0.49);
  });

  it('lifts a deep colour on the light theme', () => {
    expect(lum(accentFrom('#101060', false))).toBeGreaterThanOrEqual(0.27);
  });

  it('pulls a pale colour down on the light theme', () => {
    expect(lum(accentFrom('#fff5e0', false))).toBeLessThanOrEqual(0.46);
  });

  it('leaves a colour inside the band unchanged', () => {
    expect(accentFrom('#3fa0c8', true)).toBe('rgb(63 160 200)');
  });
});
