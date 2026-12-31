import { ref } from 'vue';
import { api } from '@/api/client';
import type { SpotifyState } from '@/api/types';
import { desktopPlayerId } from '@/lib/desktop';
import { errorMessage } from '@/lib/errors';

/** What a watch needs: the page's full detail, or only the player bar's playback. */
export type SpotifyWatchMode = 'page' | 'background';

const pollMs = 1000;
const tickMs = 250;
/** For burstMs after a command the page polls every tick, so its effect shows sooner. */
const burstMs = 4000;

type PollingOptions = {
  /** Takes a reading, and when its poll started. */
  setState: (next: SpotifyState, started: number) => void;
  /** Runs each tick, before a due poll. */
  onTick: (t: number) => void;
};

/** Polls the desktop app's Spotify state while anything watches it. */
export function createPolling({ setState, onTick }: PollingOptions) {
  /** Why the last poll failed, or ''. */
  const error = ref('');
  let inFlight = false;
  /** A page began watching while a poll was out, which asked for the background's detail only. */
  let pollAgain = false;
  /** When the last poll started, and until when the page polls every tick. */
  let polledAt = 0;
  let burstUntil = 0;

  async function refresh() {
    if (inFlight) return;
    inFlight = true;
    const started = Date.now();
    polledAt = started;
    try {
      setState(await api.spotifyState(wantsPage() ? 'page' : 'background'), started);
      error.value = '';
    } catch (e) {
      error.value = errorMessage(e);
    } finally {
      inFlight = false;
      if (pollAgain) {
        pollAgain = false;
        void refresh();
      }
    }
  }

  /**
   * Who wants the state: a page that shows it, or the app's player bar. One entry per watch;
   * `hidden` ones keep polling while the window is hidden.
   */
  const watchers: { mode: SpotifyWatchMode; hidden: boolean }[] = [];
  let tick: ReturnType<typeof setInterval> | undefined;

  /** A hidden window shows no page, so it only keeps the background's slow poll alive. */
  const wantsPage = () =>
    document.visibilityState === 'visible' && watchers.some((w) => w.mode === 'page');

  /** Polls when due: each second, or each tick after a command. */
  function runTick() {
    const t = Date.now();
    onTick(t);
    if (t - polledAt >= (t < burstUntil ? tickMs : pollMs)) void refresh();
  }

  function schedule() {
    const run =
      watchers.length > 0 &&
      (document.visibilityState === 'visible' || watchers.some((w) => w.hidden));
    if (run && !tick) {
      void refresh();
      tick = setInterval(runTick, tickMs);
    } else if (!run && tick) {
      clearInterval(tick);
      tick = undefined;
    }
  }

  /**
   * Polls while the window is visible, or hidden too when `hidden` is set, until the returned
   * function is called. Polling lasts while any watch does; the app's service polls Spotify
   * fully while any of them is a 'page' and slowly otherwise. Does nothing outside the desktop
   * app.
   */
  function watch(mode: SpotifyWatchMode, { hidden = false } = {}): () => void {
    if (!desktopPlayerId()) return () => {};
    if (!watchers.length) document.addEventListener('visibilitychange', schedule);
    const polling = !!tick;
    const entry = { mode, hidden };
    watchers.push(entry);
    schedule();
    // The poll already running may be the background's; the page wants its own at once.
    if (mode === 'page' && polling && wantsPage()) {
      if (inFlight) pollAgain = true;
      else void refresh();
    }
    let done = false;
    return () => {
      if (done) return;
      done = true;
      watchers.splice(watchers.indexOf(entry), 1);
      if (!watchers.length) document.removeEventListener('visibilitychange', schedule);
      schedule();
    };
  }

  /** Polls at once and often for a moment, so the page shows a command's effect. */
  function hurry() {
    burstUntil = Date.now() + burstMs;
    if (inFlight) pollAgain = true;
    else void refresh();
  }

  return { error, refresh, watch, hurry };
}
