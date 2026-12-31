import { computed, type Ref, shallowRef } from 'vue';
import type { SpotifyRepeat } from '@/api/types';
import type { SpotifyNowPlaying } from '@/lib/spotifyPlaying';

/** How long a control shows what it was set to after its command went, unless a reading agrees. */
const expectMs = 5000;
/**
 * How long a command may take before the next one goes: past the app's own limit on a Web API
 * call, so it only frees the queue from a request that never answers.
 */
const commandMs = 15_000;
/** How near a reading's position must come to a seek's to show it took. */
const seekSlackMs = 2000;

/** What a control sets, which the page shows at once, before a reading confirms it. */
type Settable = Pick<SpotifyNowPlaying, 'playing' | 'shuffle' | 'repeat' | 'volume'>;
type Field = keyof Settable;
/** A value a command set; sentAt is when Spotify took it, 0 before. */
type Expected = { value: unknown; sentAt: number };
/** A command waiting its turn; one with a key gives way to a later one with the same key. */
type Job = {
  key: string;
  value: unknown;
  run: () => Promise<void>;
  done: () => void;
  fail: (e: unknown) => void;
};

type CommandOptions = {
  /** The playback as last reported. */
  reported: Readonly<Ref<SpotifyNowPlaying | null>>;
  /** The position the page counts on from, and when it was taken. */
  anchor: Ref<{ positionMs: number; at: number }>;
  /** Runs after each command, whether it went through or failed. */
  onDone: () => void;
};

/** Sends commands in order, and shows what they set until a reading confirms it. */
export function createCommands({ reported, anchor, onDone }: CommandOptions) {
  /**
   * What the controls were last set to, shown over the reported playback until a reading taken
   * after the command agrees, the command fails, or expectMs pass: a reading lags a command by
   * the app's Web API poll, which would otherwise make a button jump back for a moment.
   */
  const expected = shallowRef<Partial<Record<Field, Expected>>>({});
  /** Where a seek went, held the same way: until a reading comes near it. */
  let seekHeld: { positionMs: number; at: number; uri: string; sentAt: number } | null = null;

  const nowPlaying = computed<SpotifyNowPlaying | null>(() => {
    const np = reported.value;
    const e = expected.value;
    if (!np) return np;
    const out = { ...np };
    if (e.playing) out.playing = e.playing.value as boolean;
    if (e.shuffle) out.shuffle = e.shuffle.value as boolean;
    if (e.repeat) out.repeat = e.repeat.value as SpotifyRepeat;
    if (e.volume && np.volume !== null) out.volume = e.volume.value as number;
    return out;
  });

  /**
   * Drops the expected values that a reading taken at started confirms, or that ran out; with no
   * started, only those that ran out. Returns whether the play state or a seek was dropped.
   */
  function review(started: number | null): boolean {
    // A reading taken since a command was sent tells what it did, so it may be sent again.
    if (started !== null) {
      for (const [k, v] of lastSent) if (v.at <= started) lastSent.delete(k);
    }
    const t = Date.now();
    const np = reported.value;
    const old = (x: { sentAt: number }) => x.sentAt > 0 && t - x.sentAt > expectMs;
    const after = (x: { sentAt: number }) =>
      started !== null && x.sentAt > 0 && started >= x.sentAt;
    let released = false;
    const e = { ...expected.value };
    let changed = false;
    for (const f of Object.keys(e) as Field[]) {
      const x = e[f]!;
      if (np && !old(x) && !(after(x) && np[f] === x.value)) continue;
      delete e[f];
      changed = true;
      released ||= f === 'playing';
    }
    if (changed) expected.value = e;
    const h = seekHeld;
    if (h) {
      const want = h.positionMs + (nowPlaying.value?.playing ? t - h.at : 0);
      const near = np?.track?.uri === h.uri && Math.abs(np.positionMs - want) < seekSlackMs;
      if (np?.track?.uri !== h.uri || old(h) || (after(h) && near)) {
        seekHeld = null;
        released = true;
      }
    }
    return released;
  }

  /** Counts on from the reported position, once nothing on its way holds it. */
  function reanchor() {
    anchor.value = { positionMs: nowPlaying.value?.positionMs ?? 0, at: Date.now() };
  }

  /**
   * Commands go one at a time, in the order given, so Spotify can't take them out of order. A
   * command with a key replaces one with the same key that waits its turn, which then resolves
   * unsent, and is skipped when the last one sent had the same value and no reading has come
   * since: pressing pause three times pauses once.
   */
  const jobs: Job[] = [];
  let draining = false;
  const lastSent = new Map<string, { value: unknown; at: number }>();
  async function drain() {
    if (draining) return;
    draining = true;
    while (jobs.length) {
      const j = jobs.shift()!;
      const last = lastSent.get(j.key);
      if (j.key && last && last.value === j.value) {
        j.done();
        continue;
      }
      if (!j.key) lastSent.clear();
      let timer: ReturnType<typeof setTimeout> | undefined;
      try {
        await Promise.race([
          j.run(),
          new Promise<never>((_, fail) => {
            timer = setTimeout(() => fail(new Error("Spotify didn't answer")), commandMs);
          }),
        ]);
        if (j.key) lastSent.set(j.key, { value: j.value, at: Date.now() });
        j.done();
      } catch (e) {
        lastSent.delete(j.key);
        j.fail(e);
      } finally {
        clearTimeout(timer);
      }
      onDone();
    }
    draining = false;
  }
  function send(run: () => Promise<void>, key = '', value?: unknown): Promise<void> {
    return new Promise((done, fail) => {
      const i = key ? jobs.findIndex((j) => j.key === key) : -1;
      if (i >= 0) jobs.splice(i, 1)[0]!.done();
      jobs.push({ key, value, run, done, fail });
      void drain();
    });
  }

  /** Sends a command that sets field to value, which shows at once. */
  async function setting<F extends Field>(field: F, value: Settable[F], run: () => Promise<void>) {
    const x: Expected = { value, sentAt: 0 };
    expected.value = { ...expected.value, [field]: x };
    try {
      await send(
        async () => {
          await run();
          x.sentAt = Date.now();
        },
        field,
        value,
      );
      // Replaced or skipped: what it shows runs out as a sent one would.
      if (!x.sentAt) x.sentAt = Date.now();
    } catch (e) {
      if (expected.value[field] === x) {
        const { [field]: _, ...rest } = expected.value;
        expected.value = rest;
        if (field === 'playing') reanchor();
      }
      throw e;
    }
  }
  /** Sends a play of something new, which no value a control set applies to any more. */
  function start(run: () => Promise<void>) {
    expected.value = {};
    seekHeld = null;
    return send(run);
  }
  /** Sends a seek, which shows at once. */
  async function seek(positionMs: number, run: () => Promise<void>) {
    const h = { positionMs, at: Date.now(), uri: nowPlaying.value?.track?.uri ?? '', sentAt: 0 };
    seekHeld = h;
    anchor.value = { positionMs, at: h.at };
    try {
      await send(
        async () => {
          await run();
          h.sentAt = Date.now();
        },
        'seek',
        positionMs,
      );
      if (!h.sentAt) h.sentAt = Date.now();
    } catch (e) {
      if (seekHeld === h) {
        seekHeld = null;
        reanchor();
      }
      throw e;
    }
  }

  /** Whether a pause, play or seek on its way holds the position. */
  const holdsPosition = () => !!expected.value.playing || !!seekHeld;

  return { nowPlaying, review, reanchor, send, setting, start, seek, holdsPosition };
}
