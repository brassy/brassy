import { describe, expect, it } from 'vite-plus/test';
import {
  artUrl,
  formatDuration,
  formatPlayedAt,
  formatQuality,
  formatStream,
  isHiRes,
} from './format';

describe('format', () => {
  it('keys artwork URLs to the image version', () => {
    expect(artUrl(8, 300)).toBe('/art/8?size=300');
    expect(artUrl(8, 300, 'abc123')).toBe('/art/8?size=300&v=abc123');
    expect(artUrl(undefined, 300, 'abc123')).toBeUndefined();
  });

  it('formats durations', () => {
    expect(formatDuration(0)).toBe('0:00');
    expect(formatDuration(61_000)).toBe('1:01');
    expect(formatDuration(3_725_000)).toBe('1:02:05');
  });

  it('formats quality badges', () => {
    expect(formatQuality({ codec: 'flac', bitDepth: 24, sampleRate: 96000, lossless: true })).toBe(
      'FLAC 24/96',
    );
    expect(formatQuality({ codec: 'flac', bitDepth: 16, sampleRate: 44100, lossless: true })).toBe(
      'FLAC 16/44.1',
    );
    expect(formatQuality({ codec: 'mp3', bitrate: 320, lossless: false })).toBe('MP3 320');
    expect(isHiRes({ lossless: true, bitDepth: 24, sampleRate: 44100 })).toBe(true);
    expect(isHiRes({ lossless: true, bitDepth: 16, sampleRate: 44100 })).toBe(false);
  });

  it("formats Soloist's stream badges", () => {
    expect(formatStream({ codec: 'flac', bitrate: 700_000, sampleRate: 44_100 })).toEqual({
      label: 'FLAC 44.1',
      hires: false,
    });
    expect(formatStream({ codec: 'flac', bitrate: 2_000_000, sampleRate: 96_000 })).toEqual({
      label: 'FLAC 96',
      hires: true,
    });
    expect(formatStream({ codec: 'vorbis', bitrate: 160_000, sampleRate: 44_100 })).toEqual({
      label: 'OGG 160k',
      hires: false,
    });
  });

  it('formats play times relative to now', () => {
    const now = new Date(2026, 9, 10, 15, 0);
    const at = (d: Date) => d.getTime() / 1000;
    expect(formatPlayedAt(at(new Date(2026, 9, 10, 14, 59, 30)), now)).toBe('Just now');
    expect(formatPlayedAt(at(new Date(2026, 9, 10, 14, 48)), now)).toBe('12 min ago');
    expect(formatPlayedAt(at(new Date(2026, 9, 10, 9, 5)), now)).toMatch(/^Today, /);
    expect(formatPlayedAt(at(new Date(2026, 9, 9, 23, 30)), now)).toMatch(/^Yesterday, /);
    expect(formatPlayedAt(at(new Date(2026, 8, 1, 12, 0)), now)).not.toMatch(/2026/);
    expect(formatPlayedAt(at(new Date(2025, 8, 1, 12, 0)), now)).toMatch(/2025/);
  });
});
