export type SearchScope = 'all' | 'library' | 'spotify';

const PREFIXES: Record<string, SearchScope> = {
  'spotify:': 'spotify',
  'sp:': 'spotify',
  'lib:': 'library',
  'library:': 'library',
};

// "spotify:album:…", "spotify:local:…": a Spotify URI, which is a term and not a prefix.
const SPOTIFY_URI = /^spotify:[a-z]+:/i;

/**
 * Splits a scope prefix off the start of a search text. The prefixes are `spotify:` or `sp:` for
 * Spotify and `lib:` or `library:` for the library, in any case. Spaces right after the prefix go
 * with it; the rest of the term is kept as typed. Text without a prefix, and a Spotify URI, is
 * scope All with the text unchanged. Only the first prefix is read: `sp:sp:x` is Spotify, `sp:x`.
 */
export function parseScope(text: string): { scope: SearchScope; term: string } {
  if (SPOTIFY_URI.test(text)) return { scope: 'all', term: text };
  const lower = text.toLowerCase();
  for (const [prefix, scope] of Object.entries(PREFIXES)) {
    if (lower.startsWith(prefix)) {
      return { scope, term: text.slice(prefix.length).trimStart() };
    }
  }
  return { scope: 'all', term: text };
}

/**
 * The text that parses back to the scope and term: `sp:` or `lib:` before the term, the term alone
 * for All. Spotify gets the short prefix because `spotify:` before a URI would read as a URI. A
 * term of All that itself starts with a prefix cannot be told apart from a scope.
 */
export function withScope(scope: SearchScope, term: string): string {
  if (scope === 'spotify') return `sp:${term}`;
  if (scope === 'library') return `lib:${term}`;
  return term;
}

/**
 * The term cut to at most `max` bytes of UTF-8, at a character boundary, then trimmed: the app's
 * Spotify search refuses a longer one.
 */
export function cutToBytes(term: string, max: number): string {
  const encoder = new TextEncoder();
  let out = '';
  let bytes = 0;
  for (const ch of term) {
    bytes += encoder.encode(ch).length;
    if (bytes > max) break;
    out += ch;
  }
  return out.trim();
}
