import { describe, expect, it, vi } from 'vite-plus/test';
import { BrowserPlayer, type BrowserStatus } from './useBrowserPlayer';

describe('BrowserPlayer', () => {
  it('loads, reports and stops', async () => {
    const reports: BrowserStatus[] = [];
    const p = new BrowserPlayer((s) => reports.push(s));
    const play = vi.spyOn(p.audio, 'play').mockResolvedValue();
    await p.handle({ cmd: 'load', url: '/stream/1?s=a&n=1', autoplay: true, title: 'T' });
    expect(play).toHaveBeenCalled();
    expect(p.status().url).toBe('/stream/1?s=a&n=1');

    p.audio.dispatchEvent(new Event('ended'));
    expect(reports.at(-1)).toMatchObject({
      state: 'stopped',
      ended: true,
      url: '/stream/1?s=a&n=1',
    });

    await p.handle({ cmd: 'volume', volume: 40 });
    expect(p.audio.volume).toBeCloseTo(0.4);
    await p.handle({ cmd: 'stop' });
    expect(reports.at(-1)?.state).toBe('stopped');
  });

  it('starts at the requested position', async () => {
    const p = new BrowserPlayer(() => {});
    vi.spyOn(p.audio, 'play').mockResolvedValue();
    await p.handle({ cmd: 'load', url: '/stream/3', autoplay: true, positionMs: 42000 });
    expect(p.audio.currentTime).toBe(42);
  });

  it('reports paused when autoplay is blocked', async () => {
    const reports: BrowserStatus[] = [];
    const p = new BrowserPlayer((s) => reports.push(s));
    vi.spyOn(p.audio, 'play').mockRejectedValue(new Error('NotAllowedError'));
    await p.handle({ cmd: 'load', url: '/stream/2', autoplay: true });
    expect(reports.at(-1)).toMatchObject({ state: 'paused', error: 'NotAllowedError' });
  });

  it('applies ReplayGain through Web Audio, and only once a track needs it', async () => {
    const gain = { gain: { value: 1 }, connect: vi.fn() };
    const source = { connect: vi.fn() };
    const created: unknown[] = [];
    class FakeContext {
      state = 'suspended';
      destination = {};
      resume = vi.fn().mockResolvedValue(undefined);
      constructor() {
        created.push(this);
      }
      createGain() {
        return gain;
      }
      createMediaElementSource() {
        return source;
      }
    }
    vi.stubGlobal('AudioContext', FakeContext);
    try {
      const p = new BrowserPlayer(() => {});
      vi.spyOn(p.audio, 'play').mockResolvedValue();
      await p.handle({ cmd: 'load', url: '/stream/1', autoplay: true });
      expect(created).toHaveLength(0);
      await p.handle({ cmd: 'load', url: '/stream/2', autoplay: true, gain: 0.5 });
      expect(created).toHaveLength(1);
      expect(source.connect).toHaveBeenCalledWith(gain);
      expect(gain.gain.value).toBe(0.5);
      expect((created[0] as FakeContext).resume).toHaveBeenCalled();
      await p.handle({ cmd: 'load', url: '/stream/3', autoplay: true });
      expect(gain.gain.value).toBe(1);
      expect(created).toHaveLength(1);
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe('BrowserPlayer media session', () => {
  type Handler = (d: { seekTime?: number }) => void;
  const stub = () => {
    const handlers = new Map<string, Handler>();
    const session = {
      playbackState: 'none',
      metadata: null,
      setActionHandler: vi.fn((a: string, h: Handler | null) => {
        if (h) handlers.set(a, h);
      }),
      setPositionState: vi.fn(),
    };
    Object.defineProperty(navigator, 'mediaSession', { value: session, configurable: true });
    return { handlers, session };
  };
  const actions = () => ({
    next: vi.fn().mockResolvedValue(undefined),
    previous: vi.fn().mockResolvedValue(undefined),
    seek: vi.fn().mockResolvedValue(undefined),
  });
  const restore = () => {
    // @ts-expect-error removing the stub
    delete navigator.mediaSession;
  };

  it('routes next, previous and seekto to the actions, and leaves play and pause alone', () => {
    const { handlers, session } = stub();
    try {
      const a = actions();
      new BrowserPlayer(() => {}, a);
      expect([...handlers.keys()].sort()).toEqual(['nexttrack', 'previoustrack', 'seekto']);
      expect(session.setActionHandler).not.toHaveBeenCalledWith('play', expect.anything());
      handlers.get('nexttrack')!({});
      handlers.get('previoustrack')!({});
      handlers.get('seekto')!({ seekTime: 12.5 });
      expect(a.next).toHaveBeenCalledOnce();
      expect(a.previous).toHaveBeenCalledOnce();
      expect(a.seek).toHaveBeenCalledWith(12500);
    } finally {
      restore();
    }
  });

  it('follows play and pause in playbackState', async () => {
    const { session } = stub();
    try {
      const p = new BrowserPlayer(() => {}, actions());
      vi.spyOn(p.audio, 'play').mockResolvedValue();
      await p.handle({ cmd: 'load', url: '/stream/1', autoplay: true });
      p.audio.dispatchEvent(new Event('playing'));
      expect(session.playbackState).toBe('paused');
      Object.defineProperty(p.audio, 'paused', { value: false, configurable: true });
      p.audio.dispatchEvent(new Event('playing'));
      expect(session.playbackState).toBe('playing');
      Object.defineProperty(p.audio, 'paused', { value: true, configurable: true });
      p.audio.dispatchEvent(new Event('pause'));
      expect(session.playbackState).toBe('paused');
      await p.handle({ cmd: 'stop' });
      expect(session.playbackState).toBe('none');
    } finally {
      restore();
    }
  });

  it('keeps the position state in step with the element', async () => {
    const { session } = stub();
    try {
      const p = new BrowserPlayer(() => {}, actions());
      vi.spyOn(p.audio, 'play').mockResolvedValue();
      await p.handle({ cmd: 'load', url: '/stream/1', autoplay: true });
      p.audio.dispatchEvent(new Event('loadedmetadata'));
      expect(session.setPositionState).toHaveBeenLastCalledWith();
      Object.defineProperty(p.audio, 'duration', { value: 200, configurable: true });
      p.audio.currentTime = 30;
      p.audio.dispatchEvent(new Event('seeked'));
      expect(session.setPositionState).toHaveBeenLastCalledWith({
        duration: 200,
        position: 30,
        playbackRate: 1,
      });
      p.audio.currentTime = 250;
      p.audio.dispatchEvent(new Event('seeked'));
      expect(session.setPositionState).toHaveBeenLastCalledWith({
        duration: 200,
        position: 200,
        playbackRate: 1,
      });
    } finally {
      restore();
    }
  });

  it('counts a buffering track as playing', async () => {
    const { session } = stub();
    try {
      const p = new BrowserPlayer(() => {}, actions());
      vi.spyOn(p.audio, 'play').mockResolvedValue();
      await p.handle({ cmd: 'load', url: '/stream/1', autoplay: true });
      p.audio.dispatchEvent(new Event('waiting'));
      expect(session.playbackState).toBe('playing');
    } finally {
      restore();
    }
  });

  it('registers nothing without mediaSession', () => {
    expect(() => new BrowserPlayer(() => {}, actions())).not.toThrow();
  });
});
