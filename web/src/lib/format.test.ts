import { describe, expect, it } from 'vite-plus/test';
import { accentFrom } from './color';
import { formatDuration, formatQuality, isHiRes } from './format';

describe('format', () => {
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

  it('derives readable accents', () => {
    expect(accentFrom('#000000', true)).not.toBe('rgb(0 0 0)');
    expect(accentFrom('bogus', true)).toBeNull();
  });
});
