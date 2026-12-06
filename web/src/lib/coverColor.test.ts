import { describe, expect, it } from 'vite-plus/test';
import { coverColor, dominant } from './coverColor';

const px = (...rgb: [number, number, number][]) =>
  new Uint8ClampedArray(rgb.flatMap(([r, g, b]) => [r, g, b, 255]));

describe('coverColor', () => {
  it('gives null without a URL', async () => {
    expect(await coverColor('')).toBeNull();
  });
});

describe('dominant', () => {
  it('returns a uniform colour as it is', () => {
    expect(dominant(px([200, 40, 40], [200, 40, 40]))).toBe('#c82828');
  });

  it('favours the saturated pixels over grey ones', () => {
    const c = dominant(px([30, 144, 255], [128, 128, 128], [128, 128, 128], [128, 128, 128]));
    const [r, , b] = [1, 3, 5].map((i) => parseInt(c.slice(i, i + 2), 16));
    expect(b! - r!).toBeGreaterThan(80);
  });

  it('skips near-black and near-white pixels', () => {
    expect(dominant(px([10, 10, 10], [250, 250, 250], [200, 40, 40]))).toBe('#c82828');
  });

  it('averages the whole image when nothing is colourful', () => {
    expect(dominant(px([0, 0, 0], [255, 255, 255]))).toBe('#808080');
  });
});
