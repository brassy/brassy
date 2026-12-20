import { onBeforeUnmount, ref, watch, type Ref } from 'vue';

/**
 * The open state of a menu or other popup inside root. While it is open, a click outside root
 * closes it, and so does Escape, which returns focus to trigger. Escape is heard anywhere, as focus
 * may not have moved into the popup when it opened.
 */
export function usePopup(
  root: Ref<HTMLElement | undefined>,
  trigger: Ref<HTMLElement | undefined>,
) {
  const open = ref(false);

  function close(refocus = false) {
    if (!open.value) return;
    open.value = false;
    if (refocus) trigger.value?.focus();
  }
  function outside(e: MouseEvent) {
    if (root.value && !root.value.contains(e.target as Node)) close();
  }
  function escape(e: KeyboardEvent) {
    if (e.key === 'Escape') close(true);
  }
  function unlisten() {
    document.removeEventListener('click', outside);
    document.removeEventListener('keydown', escape);
  }
  watch(open, (now) => {
    if (!now) return unlisten();
    document.addEventListener('click', outside);
    document.addEventListener('keydown', escape);
  });
  onBeforeUnmount(unlisten);

  return { open, close, toggle: () => (open.value = !open.value) };
}
