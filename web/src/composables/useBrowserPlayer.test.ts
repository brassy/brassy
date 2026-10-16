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
