import { describe, expect, it } from 'vite-plus/test';
import { cutToBytes, parseScope, withScope } from './searchScope';

describe('parseScope', () => {
  const cases: [string, string, { scope: string; term: string }][] = [
    ['no prefix', 'rock', { scope: 'all', term: 'rock' }],
    ['empty', '', { scope: 'all', term: '' }],
    ['spotify:', 'spotify:rock', { scope: 'spotify', term: 'rock' }],
    ['sp:', 'sp:rock', { scope: 'spotify', term: 'rock' }],
    ['lib:', 'lib:rock', { scope: 'library', term: 'rock' }],
    ['library:', 'library:rock', { scope: 'library', term: 'rock' }],
    ['upper case', 'Spotify:Rock', { scope: 'spotify', term: 'Rock' }],
    ['mixed case alias', 'LiB:rock', { scope: 'library', term: 'rock' }],
    ['bare spotify:', 'spotify:', { scope: 'spotify', term: '' }],
    ['bare sp:', 'sp:', { scope: 'spotify', term: '' }],
    ['bare lib:', 'lib:', { scope: 'library', term: '' }],
    ['spaces after lib:', 'lib:   two words ', { scope: 'library', term: 'two words ' }],
    ['space before the prefix', ' sp:rock', { scope: 'all', term: ' sp:rock' }],
    ['prefix mid-text', 'rock sp:jazz', { scope: 'all', term: 'rock sp:jazz' }],
    ['a longer word is no prefix', 'spx:rock', { scope: 'all', term: 'spx:rock' }],
    ['prefix word without a colon', 'spotify rock', { scope: 'all', term: 'spotify rock' }],
    [
      'album URI',
      'spotify:album:0000000000000000000001',
      { scope: 'all', term: 'spotify:album:0000000000000000000001' },
    ],
    ['local URI', 'spotify:local:a:b', { scope: 'all', term: 'spotify:local:a:b' }],
    ['list URI in upper case', 'SPOTIFY:list:x', { scope: 'all', term: 'SPOTIFY:list:x' }],
    ['only the first prefix', 'sp:lib:rock', { scope: 'spotify', term: 'lib:rock' }],
    ['a URI after a prefix', 'sp:spotify:album:x', { scope: 'spotify', term: 'spotify:album:x' }],
  ];

  it.each(cases)('%s', (_name, text, want) => {
    expect(parseScope(text)).toEqual(want);
  });

  it('reads a paste in one input event the same as typing it', () => {
    expect(parseScope('spotify:rock and roll')).toEqual({
      scope: 'spotify',
      term: 'rock and roll',
    });
  });

  it('consumes a URI typed up to its colon as a prefix', () => {
    expect(parseScope('spotify:')).toEqual({ scope: 'spotify', term: '' });
    expect(parseScope('spotify:album')).toEqual({ scope: 'spotify', term: 'album' });
  });
});

describe('withScope', () => {
  it('writes the prefix for a scope and nothing for All', () => {
    expect(withScope('all', 'rock')).toBe('rock');
    expect(withScope('library', 'rock')).toBe('lib:rock');
    expect(withScope('spotify', 'rock')).toBe('sp:rock');
  });

  it('parses back to the scope and term', () => {
    for (const scope of ['all', 'library', 'spotify'] as const) {
      for (const term of ['rock', 'two words', '', 'spotify:album:0000000000000000000001']) {
        expect(parseScope(withScope(scope, term))).toEqual({ scope, term });
      }
    }
  });

  it('keeps a Spotify URI as the term of a Spotify search', () => {
    const uri = 'spotify:album:0000000000000000000001';
    expect(parseScope(withScope('spotify', uri))).toEqual({ scope: 'spotify', term: uri });
  });
});

describe('cutToBytes', () => {
  it.each([
    ['short', 'rock', 10, 'rock'],
    ['ASCII cut', 'abcdef', 4, 'abcd'],
    ['two-byte characters whole', 'żółw', 5, 'żó'],
    ['an emoji kept whole or left out', 'ab🎵cd', 5, 'ab'],
    ['trailing space after the cut', 'ab cd', 3, 'ab'],
    ['exactly the limit', 'ąę', 4, 'ąę'],
  ])('%s', (_, term, max, want) => {
    expect(cutToBytes(term, max)).toBe(want);
  });
});
