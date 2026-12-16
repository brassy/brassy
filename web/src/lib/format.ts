import type { SoloistFormat, Track } from '@/api/types';

export function formatDuration(ms: number | undefined | null): string {
  if (!ms || ms < 0) return '0:00';
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const ss = String(s).padStart(2, '0');
  return h > 0 ? `${h}:${String(m).padStart(2, '0')}:${ss}` : `${m}:${ss}`;
}

export function formatLongDuration(ms: number): string {
  const minutes = Math.round(ms / 60000);
  if (minutes < 60) return `${minutes} min`;
  const h = Math.floor(minutes / 60);
  return `${h} h ${minutes % 60} min`;
}

function khz(rate: number): string {
  return rate % 1000 === 0 ? String(rate / 1000) : (rate / 1000).toFixed(1);
}

/** Quality badge text such as "FLAC 24/96" or "MP3 320". */
export function formatQuality(
  t: Pick<Track, 'codec' | 'bitDepth' | 'sampleRate' | 'bitrate' | 'lossless'>,
): string {
  const codec = t.codec.toUpperCase();
  if (t.lossless && t.bitDepth && t.sampleRate)
    return `${codec} ${t.bitDepth}/${khz(t.sampleRate)}`;
  if (t.bitrate) return `${codec} ${t.bitrate}`;
  return codec;
}

export function isHiRes(t: Pick<Track, 'lossless' | 'bitDepth' | 'sampleRate'>): boolean {
  return t.lossless && ((t.bitDepth ?? 0) > 16 || (t.sampleRate ?? 0) > 48000);
}

const losslessStreams = new Set(['flac', 'alac']);

/** Badge for a stream Soloist logged: "FLAC 44.1" when lossless, else "OGG 160k". */
export function formatStream(f: SoloistFormat): { label: string; hires: boolean } {
  const codec = f.codec === 'vorbis' ? 'OGG' : f.codec.toUpperCase();
  if (losslessStreams.has(f.codec))
    return { label: `${codec} ${khz(f.sampleRate)}`, hires: f.sampleRate > 48000 };
  return { label: `${codec} ${Math.round(f.bitrate / 1000)}k`, hires: false };
}

/** `version` keys the cached image to its bytes, since an artwork id can be reused. */
export function artUrl(id: number | undefined, size = 300, version?: string): string | undefined {
  return id ? `/art/${id}?size=${size}${version ? `&v=${version}` : ''}` : undefined;
}

export function formatBytes(n: number): string {
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024;
    i++;
  }
  return `${n.toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

/**
 * When something was played, relative to now: "Just now", "12 min ago", "Today, 14:05",
 * "Yesterday, 21:10", or a date for anything older.
 */
export function formatPlayedAt(unixSeconds: number, now = new Date()): string {
  const at = new Date(unixSeconds * 1000);
  const minutes = Math.floor((now.getTime() - at.getTime()) / 60_000);
  if (minutes < 1) return 'Just now';
  if (minutes < 60) return `${minutes} min ago`;
  const time = at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.round((day(now) - day(at)) / 86_400_000);
  if (days === 0) return `Today, ${time}`;
  if (days === 1) return `Yesterday, ${time}`;
  const date = at.toLocaleDateString(undefined, {
    day: 'numeric',
    month: 'short',
    year: at.getFullYear() === now.getFullYear() ? undefined : 'numeric',
  });
  return `${date}, ${time}`;
}

/**
 * Size classes for a page heading: long titles get a smaller font, and very long
 * ones are cut at three lines (the full title is in the element's title attribute).
 */
export function headingSize(text: string): string {
  if (text.length > 60) return 'text-2xl md:text-3xl line-clamp-3';
  if (text.length > 30) return 'text-3xl line-clamp-3';
  return 'text-3xl md:text-4xl';
}

/** How a driver is named in the UI. */
export function driverLabel(driver: string): string {
  return driver === 'slimproto' ? 'Squeezelite' : driver === 'upnp' ? 'UPnP' : driver;
}
