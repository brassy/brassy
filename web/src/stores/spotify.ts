import { defineStore } from 'pinia';
import { computed, ref, shallowRef, watch as watchRef } from 'vue';
import { api } from '@/api/client';
import type { SoloistSnapshot, SpotifyDevice, SpotifyRepeat, SpotifyState } from '@/api/types';
import {
  contextType,
  contextUri,
  fromSoloist,
  mergeTracks,
  soloistContext,
  soloistPlaysAccount,
  type SpotifyNowPlaying,
  spotifyUrl,
} from '@/lib/spotifyPlaying';
import { load, save } from '@/lib/storage';
import { createCommands } from './spotifyCommands';
import { createPolling } from './spotifyPolling';

export {
  contextType,
  contextUri,
  mergeTracks,
  type SpotifyNowPlaying,
  type SpotifyPlayingContext,
  spotifyUrl,
} from '@/lib/spotifyPlaying';
export type { SpotifyWatchMode } from './spotifyPolling';

/** How long a transfer shows as done without the app confirming it. */
const transferMs = 10_000;

/** A transfer the page shows as done until the account's playback reports it. */
type PendingTransfer = {
  id: string;
  name: string;
  type: string;
  volume: number | null;
  soloist: boolean;
  until: number;
};

/**
 * The desktop app's Spotify state, polled from its proxy while the app's player bar or the Spotify
 * page is watching and the window is visible. Outside the app it never polls.
 */
export const useSpotifyStore = defineStore('spotify', () => {
  const state = ref<SpotifyState | null>(null);
  const now = ref(Date.now());
  /** The position the page counts on from, and when it was taken. */
  const anchor = ref({ positionMs: 0, at: 0 });

  const soloist = computed(() => state.value?.soloist ?? null);
  const account = computed(() => state.value?.account ?? null);
  const player = computed(() => state.value?.player ?? null);
  const pending = shallowRef<PendingTransfer | null>(null);
  /**
   * The account's last position above 0, for a paused Soloist that reports 0. Right after a
   * transfer the Web API may report no playback, or 0, before it catches up. Dropped once the
   * Soloist plays or reports a position of its own.
   */
  const accountPosition = shallowRef<{ uri: string; positionMs: number } | null>(null);
  /**
   * The account's devices, with the one the playback is on marked active: a pending transfer's
   * target, or the playback's device. The device list is fetched less often than the playback,
   * so its own flags lag behind it.
   */
  const devices = computed(() => {
    const list = state.value?.devices ?? [];
    const on = pending.value?.id ?? accountHeld.value?.id ?? state.value?.player?.device?.id;
    return on ? list.map((d) => ({ ...d, active: d.id === on })) : list;
  });

  /**
   * The device picked for a play to start on while the account has no playback, which can't be
   * moved; '' for the Soloist. Held until the app reloads.
   */
  const startId = ref('');
  function setStart(id: string) {
    startId.value = id;
  }
  /**
   * Where a play starts with no account playback: the picked device while it is listed and takes
   * commands, else the Soloist, this computer; null when neither can.
   */
  const startDevice = computed(() => {
    const list = state.value?.devices ?? [];
    const usable = (d: SpotifyDevice | undefined) => (d && !d.restricted ? d : null);
    return usable(list.find((d) => d.id === startId.value)) ?? usable(list.find((d) => d.soloist));
  });

  /** Whether the connected account's device list hasn't been fetched yet. */
  const devicesLoading = computed(
    () => !!state.value?.account.connected && state.value.devices === null,
  );

  /** Whether the account has no playback to show, control or move. */
  const accountIdle = computed(() => !state.value?.player?.track);

  /**
   * Whether the page follows the Soloist rather than the account's playback: without an
   * account, while the account plays on the Soloist, or while the account has no playback and
   * the Soloist still holds a track. Soloist pushes its changes as they happen, while the
   * account's playback is only as fresh as the app's last Web API poll.
   */
  const followSoloist = computed(() => {
    const s = state.value;
    if (!s) return false;
    if (!s.account.connected) return true;
    const snap = s.soloist.snapshot;
    if (!snap?.track) return false;
    // This computer is where Spotify starts: its paused track stands for the idle account.
    if (!snap.active) return accountIdle.value && !pending.value;
    // Moving away from the Soloist: it stays active until Spotify takes the playback away.
    if (pending.value && !pending.value.soloist) return false;
    // Right after a transfer to the Soloist the Web API may not say so yet.
    const on = s.player?.device?.name;
    return !on || on === snap.deviceName;
  });

  /**
   * The device the Soloist's paused track was moved to by a pick while the account has no
   * playback; null when the track waits on the Soloist, or there is none. The track resumes there
   * on Play. The Soloist stays the page's playback, which shows the track on that device.
   */
  const soloistHeld = computed(() => {
    const s = state.value;
    const d = startDevice.value;
    if (!s?.account.connected || !s.soloist.snapshot?.track || s.soloist.snapshot.active)
      return null;
    return accountIdle.value && !pending.value && d && !d.soloist ? d : null;
  });
  /**
   * The device a pick moved the account's paused track to: Spotify answers a transfer of paused
   * playback with a server error, so it waits there for Play. Dropped once the account plays,
   * changes track or reaches that device.
   */
  const moved = shallowRef<{ deviceId: string; uri: string } | null>(null);
  const accountHeld = computed(() => {
    const m = moved.value;
    const p = state.value?.player;
    if (!m || !p?.track || p.playing || p.track.uri !== m.uri || pending.value) return null;
    const d = state.value?.devices?.find((x) => x.id === m.deviceId);
    return d && !d.restricted && d.id !== p.device?.id ? d : null;
  });
  /**
   * Holds the account's paused track on a device, or drops the hold for the device it is on.
   * Returns false when there is no paused track to hold.
   */
  function holdOn(deviceId: string) {
    const p = state.value?.player;
    if (!p?.track || p.playing) return false;
    moved.value = deviceId === p.device?.id ? null : { deviceId, uri: p.track.uri };
    return true;
  }
  /** The device a paused track waits on for Play, other than the one that last played it. */
  const heldOn = computed(() => accountHeld.value ?? soloistHeld.value);
  /** Where a held track resumes from, once a seek set it; null before. */
  const resumeAt = ref<number | null>(null);
  watchRef(
    () => [heldOn.value?.id, state.value?.soloist.snapshot?.track?.uri],
    () => {
      if (resumeAt.value === null) return;
      resumeAt.value = null;
      // The bar counts from the anchor, which the seek set: a poll repeating the position won't.
      anchor.value = { positionMs: nowPlaying.value?.positionMs ?? 0, at: Date.now() };
    },
  );
  /**
   * What Play sends for the held track: its album, playlist or show with it as the offset when it
   * came from there (Spotify documents an offset only for the first two: a show's is to verify),
   * else a track alone; null for an episode outside them, which can't play alone.
   */
  const resumeWhat = computed(() => {
    const p = state.value?.player;
    if (accountHeld.value && p?.track) {
      const ctx = p.context;
      if (ctx && ['album', 'playlist', 'show'].includes(ctx.type))
        return { contextUri: ctx.uri, offsetUri: p.track.uri };
      return p.track.uri.startsWith('spotify:track:') ? { trackUri: p.track.uri } : null;
    }
    const snap = state.value?.soloist.snapshot;
    const uri = snap?.track?.uri;
    if (!uri) return null;
    const ctx = soloistContext(snap);
    if (snap.track!.source === 'context' && ['album', 'playlist', 'show'].includes(ctx?.type ?? ''))
      return { contextUri: ctx!.uri, offsetUri: uri };
    return uri.startsWith('spotify:track:') ? { trackUri: uri } : null;
  });

  /**
   * An artist's popular tracks, which Spotify doesn't list for apps: those the Soloist playing
   * them has reported. It only reports the tracks ahead, so they are collected as the playback
   * advances, in the order seen, kept here so no page switch loses them, and start over with
   * another artist.
   */
  const collected = ref<{ uri: string; tracks: NonNullable<SoloistSnapshot['track']>[] }>({
    uri: '',
    tracks: [],
  });
  watchRef(
    state,
    (s) => {
      const snap = s?.soloist.snapshot;
      if (!snap?.track || !snap.context?.uri) return;
      const uri = contextUri(snap.context.uri);
      if (contextType(uri) !== 'artist') return;
      if (collected.value.uri !== uri) collected.value = { uri, tracks: [] };
      const next = (snap.upcoming ?? []).filter((t) => t.source === 'context');
      // Previous is the latest first; the list's order runs the other way.
      const before = (snap.previous ?? []).filter((t) => t.source === 'context').reverse();
      mergeTracks(collected.value.tracks, [...before, snap.track, ...next]);
    },
    { immediate: true },
  );

  const playing = computed<SpotifyNowPlaying | null>(() => {
    const s = state.value;
    if (!s) return null;
    if (!followSoloist.value) {
      const p = s.player;
      if (!p) return null;
      const t = pending.value;
      return asHeld({
        source: 'account',
        deviceName: t ? t.name : (p.device?.name ?? ''),
        deviceType: t ? t.type : (p.device?.type ?? ''),
        playing: p.playing,
        track: p.track
          ? {
              ...p.track,
              artists: p.track.artists ?? [],
              url: p.track.url || spotifyUrl(p.track.uri),
            }
          : null,
        positionMs: p.positionMs,
        volume: t ? t.volume : (p.device?.volume ?? null),
        shuffle: p.shuffle,
        repeat: p.repeat,
        // A transfer only goes to a device that takes commands.
        restricted: !t && !!p.device?.restricted,
        // Spotify's player reports no context for some playbacks, such as an artist's popular
        // tracks; the Soloist names it, while it is the active device or plays the same track: the two
        // report a skip at different times, and the page mustn't drop the context between them.
        context: p.context?.uri
          ? { ...p.context, name: '', coverUrl: '' }
          : soloistPlaysAccount(s.soloist.snapshot, p.track?.uri)
            ? soloistContext(s.soloist.snapshot!)
            : null,
      });
    }
    const snap = s.soloist.snapshot;
    if (!snap?.track) return null;
    const np = fromSoloist(snap, s.soloist.deviceName);
    // A restarted Soloist restores the paused track at 0 and learns its position only once it
    // plays; until then the account's last position for the same track stands in.
    const known = accountPosition.value;
    if (!np.playing && np.positionMs === 0 && known?.uri === np.track!.uri) {
      np.positionMs = known.positionMs;
    }
    return asHeld(np);
  });
  /**
   * A track waiting on the picked device: the playing device's stream, volume and play state are
   * not that device's.
   */
  function asHeld(np: SpotifyNowPlaying): SpotifyNowPlaying {
    const d = heldOn.value;
    if (!d) return np;
    Object.assign(np, {
      source: 'account',
      deviceName: d.name,
      deviceType: d.type,
      playing: false,
      volume: null,
      format: null,
      restricted: false,
    });
    if (resumeAt.value !== null) np.positionMs = resumeAt.value;
    return np;
  }

  // The Soloist reports a track by names only, so the URIs of its artists and album, which make
  // the names links, and its explicit mark are asked of Spotify once per track.
  const trackLinks = shallowRef<
    Record<string, { artistUris: string[]; albumUri: string; explicit: boolean }>
  >({});
  const linksAsked = new Set<string>();
  watchRef(
    // The account connecting while the track plays asks again.
    () => [playing.value?.track?.uri, state.value?.account.connected] as const,
    ([uri]) => {
      const t = playing.value?.track;
      if (!uri || !t || (playing.value?.source !== 'soloist' && !heldOn.value)) return;
      if (t.albumUri || t.artistUris?.length) return;
      if (!uri.startsWith('spotify:track:') || linksAsked.has(uri)) return;
      if (!state.value?.account.connected) return;
      linksAsked.add(uri);
      api
        .spotifyTrack(uri.slice('spotify:track:'.length))
        .then((r) => {
          trackLinks.value = {
            ...trackLinks.value,
            [uri]: {
              artistUris: r.artistUris ?? [],
              albumUri: r.albumUri ?? '',
              explicit: !!r.explicit,
            },
          };
        })
        .catch(() => linksAsked.delete(uri));
    },
    { immediate: true },
  );

  /** The playback as last reported. */
  const reported = computed<SpotifyNowPlaying | null>(() => {
    const np = playing.value;
    const l = np?.track && trackLinks.value[np.track.uri];
    return np && l ? { ...np, track: { ...np.track!, ...l } } : np;
  });

  const polling = createPolling({
    setState,
    onTick(t) {
      now.value = t;
      if (commands.review(null)) commands.reanchor();
    },
  });
  const commands = createCommands({ reported, anchor, onDone: polling.hurry });
  const { nowPlaying, send, setting, start } = commands;

  /** The Soloist's queued tracks, when the page follows it; the account's come from the app's API. */
  const upcoming = computed<NonNullable<SpotifyNowPlaying['track']>[]>(() => {
    if (!followSoloist.value || heldOn.value) return [];
    return (state.value?.soloist.snapshot?.upcoming ?? []).map((t) => ({
      ...t,
      artists: t.artists ?? [],
      url: spotifyUrl(t.uri),
    }));
  });

  /** The position counted on from the last one reported while playing, up to the duration. */
  const positionMs = computed(() => {
    const np = nowPlaying.value;
    if (!np) return 0;
    const elapsed = np.playing ? Math.max(0, now.value - anchor.value.at) : 0;
    const pos = anchor.value.positionMs + elapsed;
    const d = np.track?.durationMs ?? 0;
    return d > 0 ? Math.min(pos, d) : pos;
  });

  function setState(next: SpotifyState, started: number) {
    const prev = nowPlaying.value;
    const snap = next.soloist.snapshot;
    const p = next.player;
    if (snap?.playing || snap?.positionMs) accountPosition.value = null;
    else if (p?.track && p.positionMs > 0) {
      accountPosition.value = { uri: p.track.uri, positionMs: p.positionMs };
    }
    const wasHeld = !!soloistHeld.value;
    state.value = next;
    // Once the account plays the held track, the pick has done its work.
    if (wasHeld && next.player?.track) startId.value = '';
    const m = moved.value;
    if (m && (!p?.track || p.playing || p.track.uri !== m.uri || p.device?.id === m.deviceId)) {
      moved.value = null;
    }
    const t = pending.value;
    if (
      t &&
      (next.player?.device?.id === t.id || !next.account.connected || Date.now() > t.until)
    ) {
      pending.value = null;
    }
    const released = commands.review(started);
    const np = nowPlaying.value;
    // A pause, play or seek on its way counts from where it was pressed, not from a reading.
    if (!released && commands.holdsPosition()) return;
    // The account's position is as old as the app's last Web API poll, so a repeat of it is
    // not a fresh reading: keep counting from the first.
    const same =
      !released &&
      prev &&
      np &&
      prev.source === np.source &&
      prev.track?.uri === np.track?.uri &&
      prev.playing === np.playing &&
      prev.positionMs === np.positionMs;
    if (!same) anchor.value = { positionMs: np?.positionMs ?? 0, at: Date.now() };
  }

  /** Shows the play state as pressed, counting on from where the bar stands. */
  function setPlaying(on: boolean, run: () => Promise<void>) {
    anchor.value = { positionMs: positionMs.value, at: Date.now() };
    return setting('playing', on, run);
  }

  // Each control goes to the playback the page shows: the Soloist's, or else the account's.
  const viaAccount = () => !followSoloist.value;

  /** Plays the held track on its device from where it was left. */
  function resume(d: SpotifyDevice) {
    const what = resumeWhat.value;
    if (!what) return Promise.reject(new Error(`This can't be resumed on ${d.name}`));
    const positionMs = Math.max(0, Math.round(resumeAt.value ?? playing.value?.positionMs ?? 0));
    return setPlaying(true, () =>
      api.spotifyPlayer({ action: 'play', ...what, positionMs, deviceId: d.id }),
    );
  }
  const play = () => {
    const d = heldOn.value;
    if (d) return resume(d);
    return setPlaying(true, () =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'play' })
        : api.spotifySoloist({ command: 'play' }),
    );
  };
  const pause = () =>
    setPlaying(false, () =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'pause' })
        : api.spotifySoloist({ command: 'pause' }),
    );
  // A held track takes only Play and seek: the other controls would reach the Soloist.
  const control = (f: () => Promise<void>) => (heldOn.value ? Promise.resolve() : send(f));
  const next = () =>
    control(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'next' })
        : api.spotifySoloist({ command: 'skip_next' }),
    );
  const previous = () =>
    control(() =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'previous' })
        : api.spotifySoloist({ command: 'skip_prev' }),
    );
  const seek = (ms: number) => {
    if (heldOn.value) {
      // Nothing plays yet: the position only says where Play starts.
      resumeAt.value = Math.max(0, Math.round(ms));
      anchor.value = { positionMs: resumeAt.value, at: Date.now() };
      return Promise.resolve();
    }
    const positionMs = Math.max(0, Math.round(ms));
    return commands.seek(positionMs, () =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'seek', positionMs })
        : api.spotifySoloist({ command: 'seek', positionMs }),
    );
  };
  const setVolume = (v: number) => {
    if (heldOn.value) return Promise.resolve();
    const volume = Math.min(100, Math.max(0, Math.round(v)));
    return setting('volume', volume, () =>
      viaAccount()
        ? api.spotifyPlayer({ action: 'volume', volume })
        : api.spotifySoloist({ command: 'set_volume', volume }),
    );
  };

  // Spotify has no mute command: muting sets the volume to 0 and unmuting goes back to the last
  // level heard, kept across reloads so a mute survives one.
  const UNMUTE_KEY = 'brassy.spotify.unmuteVolume';
  const DEFAULT_UNMUTE = 50;
  const remembered = Number(load(UNMUTE_KEY));
  const lastVolume = ref<number | null>(
    Number.isInteger(remembered) && remembered >= 1 && remembered <= 100 ? remembered : null,
  );
  watchRef(
    () => nowPlaying.value?.volume,
    (v) => {
      if (v == null || v <= 0) return;
      lastVolume.value = v;
      save(UNMUTE_KEY, String(v));
    },
    { immediate: true },
  );
  const toggleMute = () => {
    const v = nowPlaying.value?.volume;
    return setVolume(v != null && v > 0 ? 0 : (lastVolume.value ?? DEFAULT_UNMUTE));
  };
  const setShuffle = (enabled: boolean) =>
    heldOn.value
      ? Promise.resolve()
      : setting('shuffle', enabled, () =>
          viaAccount()
            ? api.spotifyPlayer({ action: 'shuffle', enabled })
            : api.spotifySoloist({ command: 'set_shuffle', enabled }),
        );
  const setRepeat = (mode: SpotifyRepeat) =>
    heldOn.value ? Promise.resolve() : setting('repeat', mode, () => repeatTo(mode));
  async function repeatTo(mode: SpotifyRepeat) {
    if (viaAccount()) return api.spotifyPlayer({ action: 'repeat', mode });
    // Soloist has a switch for each; how the two combine is undocumented, so repeating the
    // track leaves the context switch as it is.
    if (mode === 'track') {
      return api.spotifySoloist({ command: 'set_repeat_track', enabled: true });
    }
    await api.spotifySoloist({ command: 'set_repeat_track', enabled: false });
    await api.spotifySoloist({ command: 'set_repeat_context', enabled: mode === 'context' });
  }
  /** The device a play goes to: deviceId, else the start device with no account playback. */
  const playOn = (deviceId?: string) => {
    const on = deviceId || (accountIdle.value ? startDevice.value?.id : '');
    return on ? { deviceId: on } : {};
  };
  /**
   * Plays a track of an album or playlist there, through the account on whatever device plays,
   * the Soloist included, since it is one of the account's Connect devices. With deviceId it
   * plays there; with no account playback, on the start device.
   */
  const playInContext = (contextUri: string, trackUri: string, deviceId?: string) =>
    start(() =>
      api.spotifyPlayer({ action: 'play', contextUri, offsetUri: trackUri, ...playOn(deviceId) }),
    );
  /**
   * Adds a track or episode to the account's queue: on the start device only while the account is
   * idle, as a play starts, else on the device that plays. Changes no playback, so no refresh.
   */
  const addToQueue = (uri: string) =>
    api.spotifyAddToQueue(uri, accountIdle.value ? startDevice.value?.id : undefined);
  /** Plays a track alone, with no context, on the device playInContext would pick. */
  const playTrack = (trackUri: string, deviceId?: string) =>
    start(() => api.spotifyPlayer({ action: 'play', trackUri, ...playOn(deviceId) }));
  /** Plays tracks in order, with no context, on the device playInContext would pick. */
  const playTracks = ([trackUri, ...nextUris]: string[], deviceId?: string) =>
    start(() => api.spotifyPlayer({ action: 'play', trackUri, nextUris, ...playOn(deviceId) }));
  /** Plays an album, playlist or artist from its start, on the device playInContext would pick. */
  const playContext = (contextUri: string, deviceId?: string) =>
    start(() => api.spotifyPlayer({ action: 'play', contextUri, ...playOn(deviceId) }));
  /**
   * Moves the account's playback to a device, playing there with play; without, Spotify keeps
   * its state, which in practice pauses a moved playback. The page shows it there at once, until
   * the account's playback reports it or the transfer fails.
   */
  async function transfer(deviceId: string, play = true) {
    const d = state.value?.devices?.find((x) => x.id === deviceId);
    const t: PendingTransfer | null = d
      ? {
          id: d.id,
          name: d.name,
          type: d.type,
          volume: d.volume,
          soloist: d.soloist,
          until: Date.now() + transferMs,
        }
      : null;
    pending.value = t;
    try {
      await start(() => api.spotifyTransfer(deviceId, play));
    } catch (e) {
      if (pending.value === t) pending.value = null;
      throw e;
    }
  }

  return {
    state,
    collected,
    error: polling.error,
    now,
    soloist,
    account,
    player,
    devices,
    devicesLoading,
    startDevice,
    setStart,
    holdOn,
    accountIdle,
    nowPlaying,
    followSoloist,
    held: computed(() => !!heldOn.value),
    canResume: computed(() => !!resumeWhat.value),
    upcoming,
    positionMs,
    refresh: polling.refresh,
    watch: polling.watch,
    play,
    pause,
    next,
    previous,
    seek,
    setVolume,
    toggleMute,
    setShuffle,
    setRepeat,
    playInContext,
    playTrack,
    playTracks,
    addToQueue,
    playContext,
    transfer,
  };
});
