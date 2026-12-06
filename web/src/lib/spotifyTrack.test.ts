import { describe, expect, it } from 'vite-plus/test';
import { findPlaying } from './spotifyTrack';

const uri = (n: number) => `spotify:track:${String(n).padStart(22, '0')}`;
const track = (n: number, patch: object = {}) => ({
  uri: uri(n),
  name: `Sine ${n}`,
  artists: ['Test Artist'],
  durationMs: 180_000,
  ...patch,
});
const list = [track(1), track(2, { linkedFrom: uri(20) }), track(3)];

describe('findPlaying', () => {
  it('finds the track by its URI', () => {
    expect(findPlaying(list, track(3))).toBe(2);
  });

  it('finds a relinked track by the URI it lists', () => {
    expect(findPlaying(list, track(20, { name: 'Other' }))).toBe(1);
  });

  it('finds another copy by name, artists and a length within 2 s', () => {
    expect(findPlaying(list, track(30, { name: 'Sine 1', durationMs: 181_500 }))).toBe(0);
  });

  it.each([
    ['another name', { name: 'Sine 9' }],
    ['other artists', { name: 'Sine 1', artists: ['Someone Else'] }],
    ['a length 3 s apart', { name: 'Sine 1', durationMs: 183_000 }],
  ])('finds nothing for a track with %s', (_, patch) => {
    expect(findPlaying(list, track(30, patch))).toBe(-1);
  });

  it('finds nothing when nothing plays', () => {
    expect(findPlaying(list, null)).toBe(-1);
    expect(findPlaying(list, undefined)).toBe(-1);
  });
});
