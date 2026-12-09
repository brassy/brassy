import { describe, expect, it } from 'vite-plus/test';
import { spotifySection, spotifySectionRoute, spotifySections } from './spotifySections';

describe('spotifySections', () => {
  it('starts with Home, which has no section param', () => {
    expect(spotifySections[0]).toMatchObject({ section: '', label: 'Home' });
    expect(spotifySectionRoute('')).toEqual({ name: 'spotify' });
  });

  it('gives each other section its own param and label', () => {
    const byParam = Object.fromEntries(spotifySections.map((s) => [s.section, s.label]));
    expect(byParam).toMatchObject({
      playlists: 'Playlists',
      liked: 'Liked Songs',
      albums: 'Albums',
      artists: 'Artists',
      podcasts: 'Podcasts',
    });
    expect(spotifySectionRoute('liked')).toEqual({ name: 'spotify', params: { section: 'liked' } });
  });

  it.each([
    [undefined, ''],
    ['', ''],
    ['unknown', ''],
    [['albums'], ''],
    ['albums', 'albums'],
  ])('reads the param %j as the section %j', (param, section) => {
    expect(spotifySection(param)).toBe(section);
  });
});
