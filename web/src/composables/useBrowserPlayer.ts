/**
 * The "This browser" player: an <audio> element driven by browser.command
 * events from the server, reporting its state back over the WebSocket.
 */

export interface BrowserCommand {
  cmd: 'load' | 'play' | 'pause' | 'stop' | 'seek' | 'volume';
  url?: string;
  autoplay?: boolean;
  positionMs?: number;
  volume?: number;
  muted?: boolean;
  title?: string;
  artist?: string;
  album?: string;
  artUrl?: string;
  /** ReplayGain factor (linear, 1 is unity); absent for none. */
  gain?: number;
}

export interface BrowserStatus {
  state: 'playing' | 'paused' | 'stopped' | 'loading';
  url: string;
  positionMs: number;
  durationMs: number;
  volume: number;
  muted: boolean;
  ended?: boolean;
  error?: string;
}

type Reporter = (s: BrowserStatus) => void;

export class BrowserPlayer {
  readonly audio: HTMLAudioElement;
  private url = '';
  private stopped = true;
  private lastReport = 0;
  // ReplayGain goes through Web Audio, set up the first time a track needs it: once
  // routed there, the element plays only through the context.
  private ctx?: AudioContext;
  private gainNode?: GainNode;

  constructor(private report: Reporter) {
    this.audio = new Audio();
    this.audio.preload = 'auto';
    const a = this.audio;
    const send = (extra: Partial<BrowserStatus> = {}) => this.send(extra);
    a.addEventListener('playing', () => send());
    a.addEventListener('pause', () => send());
    a.addEventListener('waiting', () => send({ state: 'loading' }));
    a.addEventListener('seeked', () => send());
    a.addEventListener('volumechange', () => send());
    a.addEventListener('loadedmetadata', () => send());
    a.addEventListener('ended', () => {
      this.stopped = true;
      send({ state: 'stopped', ended: true });
    });
    a.addEventListener('error', () => {
      this.stopped = true;
      send({ state: 'stopped', error: a.error?.message || 'playback error' });
    });
    a.addEventListener('timeupdate', () => {
      if (Date.now() - this.lastReport > 5000) send();
    });
  }

  status(extra: Partial<BrowserStatus> = {}): BrowserStatus {
    const a = this.audio;
    const state: BrowserStatus['state'] = this.stopped
      ? 'stopped'
      : a.paused
        ? 'paused'
        : 'playing';
    return {
      state,
      url: this.url,
      positionMs: Math.round(a.currentTime * 1000),
      durationMs: Number.isFinite(a.duration) ? Math.round(a.duration * 1000) : 0,
      volume: Math.round(a.volume * 100),
      muted: a.muted,
      ...extra,
    };
  }

  private send(extra: Partial<BrowserStatus> = {}) {
    this.lastReport = Date.now();
    this.report(this.status(extra));
  }

  async handle(c: BrowserCommand) {
    const a = this.audio;
    switch (c.cmd) {
      case 'load':
        this.url = c.url ?? '';
        this.stopped = false;
        this.setGain(c.gain);
        a.src = this.url;
        // Start at the requested position before playing, so the beginning of the
        // track is never heard (the media element applies it once metadata loads).
        if (c.positionMs) a.currentTime = c.positionMs / 1000;
        this.setMediaSession(c);
        if (c.autoplay) await this.tryPlay();
        else this.send({ state: 'paused' });
        break;
      case 'play':
        this.stopped = false;
        await this.tryPlay();
        break;
      case 'pause':
        a.pause();
        break;
      case 'stop':
        this.stopped = true;
        a.pause();
        a.removeAttribute('src');
        a.load();
        this.send({ state: 'stopped' });
        this.url = '';
        break;
      case 'seek':
        a.currentTime = (c.positionMs ?? 0) / 1000;
        break;
      case 'volume':
        if (c.volume !== undefined) a.volume = Math.min(1, Math.max(0, c.volume / 100));
        if (c.muted !== undefined) a.muted = c.muted;
        break;
    }
  }

  /** Applies a track's ReplayGain factor, or unity for none. */
  private setGain(gain?: number) {
    const g = gain && gain > 0 ? gain : 1;
    if (!this.gainNode) {
      if (g === 1 || typeof AudioContext === 'undefined') return;
      try {
        this.ctx = new AudioContext();
        this.gainNode = this.ctx.createGain();
        this.ctx.createMediaElementSource(this.audio).connect(this.gainNode);
        this.gainNode.connect(this.ctx.destination);
      } catch {
        this.ctx = undefined;
        this.gainNode = undefined;
        return;
      }
    }
    this.gainNode.gain.value = g;
  }

  private async tryPlay() {
    try {
      // A context created without a user gesture starts suspended; resuming can
      // wait for one, so it is not awaited.
      if (this.ctx?.state === 'suspended') void this.ctx.resume().catch(() => {});
      await this.audio.play();
    } catch (e) {
      // Usually the autoplay policy: report paused so the UI shows a play button.
      this.send({ state: 'paused', error: e instanceof Error ? e.message : String(e) });
    }
  }

  private setMediaSession(c: BrowserCommand) {
    if (!('mediaSession' in navigator)) return;
    try {
      navigator.mediaSession.metadata = new MediaMetadata({
        title: c.title ?? '',
        artist: c.artist ?? '',
        album: c.album ?? '',
        artwork: c.artUrl
          ? [{ src: c.artUrl.replace(/size=\d+/, 'size=300'), sizes: '300x300' }]
          : [],
      });
    } catch {
      /* unsupported */
    }
  }
}
