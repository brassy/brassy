import { describe, expect, it } from 'vite-plus/test';
import { archiveName, folderLabel, inArchive, isArchive } from './archive';

describe('archive', () => {
  it('recognises zip folders', () => {
    expect(isArchive('Artist - Album.zip')).toBe(true);
    expect(isArchive('Album.ZIP')).toBe(true);
    expect(isArchive('Album')).toBe(false);
    expect(folderLabel('Artist - Album.zip')).toBe('Artist - Album');
    expect(folderLabel('Album')).toBe('Album');
  });

  it('finds tracks inside archives', () => {
    expect(inArchive('Bandcamp/Album.zip/01 Track.flac')).toBe(true);
    expect(inArchive('Album.zip/CD1/01.flac')).toBe(true);
    expect(inArchive('Album/01 Track.flac')).toBe(false);
    expect(inArchive('Album/track.zip')).toBe(false);
    expect(inArchive(undefined)).toBe(false);
    expect(archiveName('Bandcamp/Album.zip/01 Track.flac')).toBe('Album.zip');
    expect(archiveName('Album/01 Track.flac')).toBeUndefined();
  });
});
