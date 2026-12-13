import { afterEach, beforeEach, describe, expect, it, vi } from 'vite-plus/test';

const key = 'musicd.recentSearches';
const spotifyKey = 'musicd.spotify.recentSearches';

// The list is module state loaded once, so each test loads a fresh copy of the module.
async function fresh() {
  vi.resetModules();
  const { useRecentSearches } = await import('./useRecentSearches');
  return useRecentSearches();
}

beforeEach(() => localStorage.clear());
afterEach(() => localStorage.clear());

describe('useRecentSearches', () => {
  it('lists the newest first and keeps a term once, whatever its case', async () => {
    const r = await fresh();
    r.add('sine');
    r.add('Square');
    r.add('  SINE ');
    expect(r.items.value).toEqual(['SINE', 'Square']);
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual(['SINE', 'Square']);
  });

  it('ignores a blank term', async () => {
    const r = await fresh();
    r.add('   ');
    expect(r.items.value).toEqual([]);
    expect(localStorage.getItem(key)).toBeNull();
  });

  it('keeps the 8 newest', async () => {
    const r = await fresh();
    for (let i = 1; i <= 10; i++) r.add(`term ${i}`);
    expect(r.items.value).toHaveLength(8);
    expect(r.items.value[0]).toBe('term 10');
    expect(r.items.value[7]).toBe('term 3');
  });

  it('removes one term and clears them all', async () => {
    const r = await fresh();
    r.add('a');
    r.add('b');
    r.remove('a');
    expect(r.items.value).toEqual(['b']);
    r.clear();
    expect(r.items.value).toEqual([]);
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual([]);
  });

  it('loads what an earlier visit saved', async () => {
    localStorage.setItem(key, JSON.stringify(['x', 'y']));
    expect((await fresh()).items.value).toEqual(['x', 'y']);
  });

  it.each(['not json', '{"a":1}', '7'])('starts empty from corrupt storage %s', async (raw) => {
    localStorage.setItem(key, raw);
    expect((await fresh()).items.value).toEqual([]);
  });

  it('drops entries that are not strings', async () => {
    localStorage.setItem(key, JSON.stringify(['ok', 3, null, '  ']));
    expect((await fresh()).items.value).toEqual(['ok']);
  });

  it("seeds the list once from the Spotify box's terms, as Spotify searches", async () => {
    localStorage.setItem(spotifyKey, JSON.stringify(['sine', 'square']));
    const r = await fresh();
    expect(r.items.value).toEqual(['sp:sine', 'sp:square']);
    expect(JSON.parse(localStorage.getItem(key)!)).toEqual(['sp:sine', 'sp:square']);
    r.clear();
    expect((await fresh()).items.value).toEqual([]);
  });

  it('keeps its own list over the old terms', async () => {
    localStorage.setItem(key, JSON.stringify(['rock']));
    localStorage.setItem(spotifyKey, JSON.stringify(['sine']));
    expect((await fresh()).items.value).toEqual(['rock']);
  });
});
