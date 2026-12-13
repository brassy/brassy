import { readonly, ref } from 'vue';
import { load, save } from '@/lib/storage';

// The search texts the user ran in the top bar, newest first, kept in this browser: each is the
// term with its scope's prefix (`withScope`), so picking one searches the same place again.
// Module-level state, loaded once, so every component sees the same list.
const key = 'brassy.recentSearches';
const max = 8;

function parse(raw: string | null): string[] {
  try {
    const v: unknown = JSON.parse(raw ?? '[]');
    if (!Array.isArray(v)) return [];
    return v.filter((s): s is string => typeof s === 'string' && s.trim() !== '').slice(0, max);
  } catch {
    return [];
  }
}

function read(): string[] {
  return parse(load(key));
}

const items = ref<string[]>(read());

function write(next: string[]) {
  items.value = next;
  save(key, JSON.stringify(next));
}

export function useRecentSearches() {
  return {
    items: readonly(items),
    /** Remembers a text as the newest, once, whatever its case. */
    add(text: string) {
      const t = text.trim();
      if (!t) return;
      const lower = t.toLowerCase();
      write([t, ...items.value.filter((s) => s.toLowerCase() !== lower)].slice(0, max));
    },
    remove(text: string) {
      write(items.value.filter((s) => s !== text));
    },
    clear() {
      write([]);
    },
  };
}
