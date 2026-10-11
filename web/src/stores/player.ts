import { defineStore } from 'pinia';
import { computed, onScopeDispose, ref } from 'vue';
import type { Session } from '@/api/types';
import { connected, disconnectedAt } from '@/lib/connection';
import { useDevicesStore } from './devices';

export const usePlayerStore = defineStore('player', () => {
  const sessions = ref<Record<string, Session>>({});
  const now = ref(Date.now());
  const timer = setInterval(() => (now.value = Date.now()), 250);
  onScopeDispose(() => clearInterval(timer));

  const devices = useDevicesStore();
  const session = computed<Session | undefined>(() => sessions.value[devices.activeId]);
  /**
   * What another app plays on the selected player, when it streams a track from this
   * server. While set, it is shown instead of the session's own track and position.
   */
  const external = computed(() =>
    session.value?.detached ? (session.value.external ?? null) : null,
  );
  const track = computed(() => external.value?.track ?? session.value?.track ?? null);
  const playing = computed(() => session.value?.state === 'playing');
  const durationMs = computed(() => (external.value ?? session.value)?.durationMs ?? 0);

  /** Position interpolated between server updates. */
  const positionMs = computed(() => {
    const s = external.value ?? session.value;
    if (!s) return 0;
    let pos = s.positionMs;
    // While musicd is unreachable nothing is known about the player: hold the
    // position where the connection dropped rather than guess.
    const at = connected.value || !disconnectedAt.value ? now.value : disconnectedAt.value;
    if (s.state === 'playing' && s.positionAt > 0) pos += Math.max(0, at - s.positionAt);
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
    const rebase = (at: number) => (at ? Date.now() : 0);
    sessions.value[s.deviceId] = {
      ...s,
      positionAt: rebase(s.positionAt),
      external: s.external ? { ...s.external, positionAt: rebase(s.external.positionAt) } : null,
    };
  }

  function setAll(list: Session[], force = false) {
    for (const s of list) set(s, force);
  }

  /**
   * The session to move when playback is transferred to `target`, or null if
   * there is nothing to move. The source is never the target itself:
   * - the selected device's session, if it has something loaded (the picker can
   *   be switched to the target before transferring, or both players can be
   *   playing different things);
   * - otherwise another online player that is actually playing. Paused sessions
   *   of other players don't count: they are often left over from closed tabs, and
   *   neither does the target's twin or a hidden one.
   * The target may be playing; its queue is replaced.
   */
  function transferSource(target: string): string | null {
    const isPlaying = (s?: Session) => !!s && (s.state === 'playing' || s.state === 'loading');
    const sel = sessions.value[devices.activeId];
    if (
      sel &&
      sel.deviceId !== target &&
      sel.queueLength > 0 &&
      sel.index >= 0 &&
      sel.state !== 'stopped' &&
      (sel.online || isPlaying(sel))
    ) {
      return sel.deviceId;
    }
    // The target's twin (the same player through its other driver) and hidden
    // twins are not "elsewhere": a WiiM's UPnP side reports playing while its
    // Squeezelite side plays.
    const twin = devices.devices.find((d) => d.id === target)?.settings.twin;
    const hidden = new Set(devices.devices.filter((d) => d.hidden).map((d) => d.id));
    const playingElsewhere = Object.values(sessions.value).find(
      (s) =>
        s.deviceId !== target &&
        s.deviceId !== twin &&
        !hidden.has(s.deviceId) &&
        s.online &&
        !s.detached &&
        isPlaying(s),
    );
    return playingElsewhere?.deviceId ?? null;
  }

  /**
   * Shows `target` as already loading what `source` plays, at its current position,
   * until the server reports the real state. Moving playback takes the server a
   * moment (stop the source, load and seek the target), and without this the UI
   * would show the stopped source or the target's old state meanwhile. Returns a
   * function that restores the target's previous state if the move fails.
   */
  function previewTransfer(source: string, target: string): () => void {
    const src = sessions.value[source];
    const dst = sessions.value[target];
    if (!src) return () => {};
    let pos = src.positionMs;
    if (src.state === 'playing' && src.positionAt > 0)
      pos += Math.max(0, Date.now() - src.positionAt);
    if (src.durationMs > 0) pos = Math.min(pos, src.durationMs);
    sessions.value[target] = {
      ...src,
      deviceId: target,
      state: 'loading',
      positionMs: pos,
      positionAt: 0,
      volume: dst?.volume ?? src.volume,
      muted: dst?.muted ?? src.muted,
      online: dst?.online ?? true,
      detached: false,
      external: null,
      gapless: dst?.gapless ?? false,
      error: undefined,
      // Any server update for the target replaces the preview.
      rev: dst?.rev ?? 0,
    };
    return () => {
      if (sessions.value[target]?.rev !== (dst?.rev ?? 0)) return; // the server has spoken
      if (dst) sessions.value[target] = dst;
      else delete sessions.value[target];
    };
  }

  return {
    sessions,
    session,
    external,
    track,
    playing,
    positionMs,
    durationMs,
    now,
    set,
    setAll,
    transferSource,
    previewTransfer,
  };
});
