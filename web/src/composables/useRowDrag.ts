import { ref } from 'vue';

/**
 * Reordering a list's rows by dragging them, as in the queue and the library's playlists. Rows
 * are keyed by position; move is called with the dragged row's position and where it was dropped.
 * line(i) is the class that draws the drop line on row i: above it when the row moves up, below
 * it when the row moves down.
 */
export function useRowDrag(move: (from: number, to: number) => void) {
  const from = ref<number | null>(null);
  const over = ref<number | null>(null);

  function reset() {
    from.value = over.value = null;
  }
  function drop(to: number) {
    const start = from.value;
    reset();
    if (start !== null && start !== to) move(start, to);
  }
  function line(i: number) {
    if (over.value !== i || from.value === null || from.value === i) return '';
    return from.value > i ? 'border-t-2 border-accent' : 'border-b-2 border-accent';
  }
  return { from, over, drop, line, reset };
}
