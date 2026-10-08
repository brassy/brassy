import { defineStore } from 'pinia';
import { computed, onScopeDispose, ref } from 'vue';
import type { Session } from '@/api/types';
import { useDevicesStore } from './devices';

export const usePlayerStore = defineStore('player', () => {
  const sessions = ref<Record<string, Session>>({});
  const now = ref(Date.now());
  const timer = setInterval(() => (now.value = Date.now()), 250);
  onScopeDispose(() => clearInterval(timer));

  const devices = useDevicesStore();
  const session = computed<Session | undefined>(() => sessions.value[devices.activeId]);
  const track = computed(() => session.value?.track ?? null);
  const playing = computed(() => session.value?.state === 'playing');

  /** Position interpolated between server updates. */
  const positionMs = computed(() => {
    const s = session.value;
    if (!s) return 0;
    let pos = s.positionMs;
    if (s.state === 'playing' && s.positionAt > 0) pos += Math.max(0, now.value - s.positionAt);
    return s.durationMs > 0 ? Math.min(pos, s.durationMs) : pos;
  });

  /**
   * Stores a session update. REST responses and WebSocket events can arrive out of
   * order, so updates older than the one we have are dropped unless forced (after a
   * reconnect the server may have restarted and its revisions start again).
   */
  function set(s: Session, force = false) {
    const cur = sessions.value[s.deviceId];
    if (!force && cur && s.rev < cur.rev) return;
    // Re-base the sample time on our own clock to avoid server/client clock skew.
    sessions.value[s.deviceId] = { ...s, positionAt: s.positionAt ? Date.now() : 0 };
  }

  function setAll(list: Session[], force = false) {
    for (const s of list) set(s, force);
  }

  return { sessions, session, track, playing, positionMs, now, set, setAll };
});
