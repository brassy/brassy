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

  function set(s: Session) {
    // Re-base the sample time on our own clock to avoid server/client clock skew.
    sessions.value[s.deviceId] = { ...s, positionAt: s.positionAt ? Date.now() : 0 };
  }

  function setAll(list: Session[]) {
    for (const s of list) set(s);
  }

  return { sessions, session, track, playing, positionMs, set, setAll };
});
