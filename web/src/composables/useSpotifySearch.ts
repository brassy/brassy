import { readonly, ref } from 'vue';

// The Spotify search box's text, its debounced term, and whether the page shows the search's
// results or an opened album or artist in place of what plays. Shared so that the player bar can
// close the search and a name anywhere can open it.
const text = ref('');
const term = ref('');
const open = ref(false);

export function useSpotifySearch() {
  return {
    text,
    term,
    open: readonly(open),
    show: () => (open.value = true),
    /** Shows what plays again; the term and the opened albums stay for the next show. */
    close: () => (open.value = false),
    reset: () => {
      text.value = '';
      term.value = '';
      open.value = false;
    },
  };
}
