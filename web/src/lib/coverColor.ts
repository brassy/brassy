const SIZE = 24;
const cache = new Map<string, string | null>();

const hex = (r: number, g: number, b: number) =>
  '#' + [r, g, b].map((c) => Math.round(c).toString(16).padStart(2, '0')).join('');

/**
 * An accent colour (#rrggbb) for a cover image, favouring saturated, mid-brightness pixels, as
 * the server does for Brassy's own artwork. Null when the image can't be read: a host that
 * sends no CORS headers taints the canvas, and then the default accent applies.
 */
export function coverColor(url: string): Promise<string | null> {
  if (!url) return Promise.resolve(null);
  if (cache.has(url)) return Promise.resolve(cache.get(url)!);
  return new Promise((resolve) => {
    const done = (c: string | null) => {
      cache.set(url, c);
      resolve(c);
    };
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.onerror = () => done(null);
    img.onload = () => {
      try {
        const canvas = document.createElement('canvas');
        canvas.width = canvas.height = SIZE;
        const ctx = canvas.getContext('2d', { willReadFrequently: true });
        if (!ctx) return done(null);
        ctx.drawImage(img, 0, 0, SIZE, SIZE);
        done(dominant(ctx.getImageData(0, 0, SIZE, SIZE).data));
      } catch {
        done(null);
      }
    };
    img.src = url;
  });
}

/** The accent of RGBA pixels: saturation-weighted, skipping near-black and near-white ones. */
export function dominant(px: Uint8ClampedArray): string {
  let rs = 0,
    gs = 0,
    bs = 0,
    ws = 0,
    ra = 0,
    ga = 0,
    ba = 0;
  for (let i = 0; i < px.length; i += 4) {
    const r = px[i]!,
      g = px[i + 1]!,
      b = px[i + 2]!;
    ra += r;
    ga += g;
    ba += b;
    const mx = Math.max(r, g, b);
    const mn = Math.min(r, g, b);
    const l = (mx + mn) / 2;
    if (mx === 0 || l < 25 || l > 235) continue;
    const sat = (mx - mn) / mx;
    const w = sat * sat + 0.01;
    rs += r * w;
    gs += g * w;
    bs += b * w;
    ws += w;
  }
  if (ws < 0.5) {
    const n = px.length / 4;
    return hex(ra / n, ga / n, ba / n);
  }
  return hex(rs / ws, gs / ws, bs / ws);
}
