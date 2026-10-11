import { onBeforeUnmount, onMounted } from 'vue';
import { useRouter } from 'vue-router';
import { usePlayerStore } from '@/stores/player';
import { usePlayback } from './usePlayback';
import { useReconnecting } from './useReconnecting';

function typing(e: KeyboardEvent): boolean {
  const t = e.target as HTMLElement | null;
  return !!t && (t.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(t.tagName));
}

/** Global shortcuts: space, ←/→ seek, shift+←/→ track, / search, q queue. */
export function useKeyboard() {
  const pb = usePlayback();
  const player = usePlayerStore();
  const router = useRouter();
  const reconnecting = useReconnecting();
  const playbackKeys = new Set([' ', 'ArrowLeft', 'ArrowRight']);

  function onKey(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey || typing(e)) return;
    // Like the controls, playback shortcuts wait while musicd or the player reconnects.
    if (playbackKeys.has(e.key) && reconnecting.value) {
      e.preventDefault();
      return;
    }
    switch (e.key) {
      case ' ':
        e.preventDefault();
        void pb.toggle();
        break;
      case 'ArrowLeft':
        e.preventDefault();
        if (e.shiftKey) void pb.previous();
        else void pb.seek(Math.max(0, player.positionMs - 10000));
        break;
      case 'ArrowRight':
        e.preventDefault();
        if (e.shiftKey) void pb.next();
        else void pb.seek(player.positionMs + 10000);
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
