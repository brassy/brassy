import { computed, ref, watchEffect, type Ref } from 'vue';

/**
 * Shows a value the user just chose until the server confirms it, instead of
 * briefly snapping back to the old value while the player catches up.
 *
 * `matches(server, held)` decides when the server has caught up. After `timeoutMs`
 * the server value wins regardless, so a command the player refused cannot stick.
 * `now` must be a ticking clock (milliseconds) so the timeout is noticed.
 */
export function useHeld<T>(
  server: () => T,
  expected: (held: T, heldAt: number, now: number) => T,
  matches: (server: T, expected: T) => boolean,
  now: Ref<number>,
  timeoutMs = 3000,
) {
  const held = ref<{ value: T; at: number } | null>(null) as Ref<{ value: T; at: number } | null>;

  const state = computed(() => {
    const h = held.value;
    const s = server();
    if (!h) return { value: s, done: false };
    const exp = expected(h.value, h.at, now.value);
    if (now.value - h.at > timeoutMs || matches(s, exp)) return { value: s, done: true };
    return { value: exp, done: false };
  });

  watchEffect(() => {
    if (state.value.done) held.value = null;
  });

  return {
    value: computed(() => state.value.value),
    hold: (v: T) => (held.value = { value: v, at: Date.now() }),
    /** Drops a held value, so the server's shows at once. */
    clear: () => (held.value = null),
  };
}
