import type { Track } from '@/api/types';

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

export function artUrl(id: number | undefined, size = 300): string | undefined {
  return id ? `/art/${id}?size=${size}` : undefined;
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
