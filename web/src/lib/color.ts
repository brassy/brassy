/** Adjusts an artwork colour so it reads well as an accent on a dark or light background. */
export function accentFrom(hex: string | undefined, dark: boolean): string | null {
  const m = hex?.match(/^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i);
  if (!m) return null;
  let [r, g, b] = [m[1], m[2], m[3]].map((x) => parseInt(x!, 16)) as [number, number, number];
  const lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
  const target = dark ? 0.6 : 0.4;
  if (dark ? lum < target : lum > target) {
    const mix = dark ? 255 : 0;
    const t = Math.min(0.85, Math.abs(target - lum) * 1.6);
    [r, g, b] = [r, g, b].map((c) => Math.round(c + (mix - c) * t)) as [number, number, number];
  }
  return `rgb(${r} ${g} ${b})`;
}
