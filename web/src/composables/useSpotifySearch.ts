import { readonly, ref } from 'vue';

// Whether the Spotify page shows an opened album or artist in place of what plays, and the search
// URL it was opened from, which Back returns to. Shared so that the player bar can close it and a
// name anywhere can open it.
const open = ref(false);
const from = ref<string | null>(null);

// The term the search page's Spotify results are for. Typing in the top bar reaches it 300 ms after
// the URL's term settles, so a burst of keys sends Spotify one request; Enter, a picked recent
// search and any other way to the URL reach it at once. Module state, as the search page is mounted
// anew for every URL.
const settleMs = 300;
const settled = ref('');
let typing = '';
let timer: ReturnType<typeof setTimeout> | undefined;

function run(term: string) {
  clearTimeout(timer);
  typing = '';
  settled.value = term;
}

export function useSpotifySearch() {
  return {
    open: readonly(open),
    from: readonly(from),
    show: () => (open.value = true),
    /** Shows what plays again; the opened albums stay for the next show. */
    close: () => (open.value = false),
    setFrom: (path: string | null) => (from.value = path),
    reset: () => {
      open.value = false;
      from.value = null;
    },
    settled: readonly(settled),
    /** The top bar's typing put this term in the URL: Spotify gets it once the typing pauses. */
    typed: (term: string) => {
      clearTimeout(timer);
      typing = term;
      timer = setTimeout(() => run(term), settleMs);
    },
    /** Enter or a picked recent search: Spotify gets the term at once. */
    run,
    /** The URL's term, from the search page: at once, unless typing is about to settle on it. */
    follow: (term: string) => {
      if (term !== typing && term !== settled.value) run(term);
    },
  };
}
