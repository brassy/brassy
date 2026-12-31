import { onBeforeUnmount, onMounted } from 'vue';
import { useRouter } from 'vue-router';
import { useNowPlayingSource } from './useNowPlayingSource';

function typing(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null;
  return !!t && (t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName));
}

function onButton(e: KeyboardEvent): boolean {
  return e.target instanceof Element && e.target.matches('button, summary');
}

/** Global shortcuts: space, ←/→ seek, shift+←/→ track, / search, q queue. */
export function useKeyboard() {
  // The keys act on what the player bar shows: Brassy's player or Spotify.
  const src = useNowPlayingSource();
  const router = useRouter();
  const playbackKeys = new Set([' ', 'ArrowLeft', 'ArrowRight']);
  // Whether Tab, not the pointer, was used last, so that focus came from the keyboard.
  let tabbed = false;

  function onPointer() {
    tabbed = false;
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Tab') tabbed = true;
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || typing(e)) return;
    // Left to the browser, which presses the button.
    if (e.key === ' ' && tabbed && onButton(e)) return;
    // Like the controls, playback shortcuts wait while Brassy or its player reconnects, or while
    // the app cannot reach Spotify or its device takes no commands.
    if (playbackKeys.has(e.key) && src.state.value.disabled) {
      e.preventDefault();
      return;
    }
    switch (e.key) {
      case ' ':
        e.preventDefault();
        void src.toggle();
        break;
      case 'ArrowLeft':
        e.preventDefault();
        if (e.shiftKey) void src.previous();
        else void src.seek(Math.max(0, src.state.value.positionMs - 10000));
        break;
      case 'ArrowRight':
        e.preventDefault();
        if (e.shiftKey) void src.next();
        else void src.seek(src.state.value.positionMs + 10000);
        break;
      case '/':
        e.preventDefault();
        document.querySelector<HTMLInputElement>('#global-search')?.focus();
        break;
      case 'q':
        void router.push({ name: 'queue' });
        break;
    }
  }

  onMounted(() => {
    window.addEventListener('keydown', onKey);
    window.addEventListener('pointerdown', onPointer, true);
  });
  onBeforeUnmount(() => {
    window.removeEventListener('keydown', onKey);
    window.removeEventListener('pointerdown', onPointer, true);
  });
}
