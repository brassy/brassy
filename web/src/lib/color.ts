/** Below this chroma, (max - min) / 255, a colour is too grey to be an accent. */
const MIN_CHROMA = 0.08;
/** Relative luminance bands the accent is pulled into, per theme. */
const DARK_BAND: [number, number] = [0.5, 0.72];
const LIGHT_BAND: [number, number] = [0.28, 0.45];

/**
 * Adjusts an artwork colour so it reads well as an accent on a dark or light background: its
 * luminance is clamped into the theme's band, and a colourless cover gives null so the default
 * accent applies.
 */
export function accentFrom(hex: string | undefined, dark: boolean): string | null {
  const m = hex?.match(/^#([0-9a-f]{2})([0-9a-f]{2})([0-9a-f]{2})$/i);
  if (!m) return null;
  let [r, g, b] = [m[1], m[2], m[3]].map((x) => parseInt(x!, 16)) as [number, number, number];
  if ((Math.max(r, g, b) - Math.min(r, g, b)) / 255 < MIN_CHROMA) return null;
  const lum = (0.2126 * r + 0.7152 * g + 0.0722 * b) / 255;
  const [lo, hi] = dark ? DARK_BAND : LIGHT_BAND;
  if (lum < lo) {
    const t = (lo - lum) / (1 - lum);
    [r, g, b] = [r, g, b].map((c) => Math.round(c + (255 - c) * t)) as [number, number, number];
  } else if (lum > hi) {
    const t = 1 - hi / lum;
    [r, g, b] = [r, g, b].map((c) => Math.round(c * (1 - t))) as [number, number, number];
  }
  return `rgb(${r} ${g} ${b})`;
}
