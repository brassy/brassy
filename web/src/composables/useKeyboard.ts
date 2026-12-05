import { onBeforeUnmount, onMounted } from 'vue';
import { useRouter } from 'vue-router';
import { useNowPlayingSource } from './useNowPlayingSource';

function typing(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null;
  return !!t && (t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName));
}

/** Global shortcuts: space, ←/→ seek, shift+←/→ track, / search, q queue. */
export function useKeyboard() {
  // The keys act on what the player bar shows: musicd's player or Spotify.
  const src = useNowPlayingSource();
  const router = useRouter();
  const playbackKeys = new Set([' ', 'ArrowLeft', 'ArrowRight']);

  function onKey(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey || typing(e)) return;
    // Like the controls, playback shortcuts wait while musicd or its player reconnects, or while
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

  onMounted(() => window.addEventListener('keydown', onKey));
  onBeforeUnmount(() => window.removeEventListener('keydown', onKey));
}
