import { readonly, ref } from 'vue';
import { load, save } from '@/lib/storage';

// The Spotify search terms the user ran, newest first, kept in this browser. Module-level state,
// loaded once, so every component sees the same list.
const key = 'musicd.spotify.recentSearches';
const max = 8;

function read(): string[] {
  try {
    const v: unknown = JSON.parse(load(key) ?? '[]');
    if (!Array.isArray(v)) return [];
    return v.filter((s): s is string => typeof s === 'string' && s.trim() !== '').slice(0, max);
  } catch {
    return [];
  }
}

const items = ref<string[]>(read());

function write(next: string[]) {
  items.value = next;
  save(key, JSON.stringify(next));
}

export function useRecentSearches() {
  return {
    items: readonly(items),
    /** Remembers a term as the newest, once, whatever its case. */
    add(term: string) {
      const t = term.trim();
      if (!t) return;
      const lower = t.toLowerCase();
      write([t, ...items.value.filter((s) => s.toLowerCase() !== lower)].slice(0, max));
    },
    remove(term: string) {
      write(items.value.filter((s) => s !== term));
    },
    clear() {
      write([]);
    },
  };
}
