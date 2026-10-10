import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { flushPromises, mount } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { afterEach, beforeAll, describe, expect, it, vi } from 'vite-plus/test';
import FileInfoDialog from './FileInfoDialog.vue';

describe('FileInfoDialog', () => {
  beforeAll(() => {
    // happy-dom has no modal dialogs.
    HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
      this.open = true;
    };
  });
  afterEach(() => vi.unstubAllGlobals());

  it('lists the file details', async () => {
    const track = {
      id: 5,
      title: 'Hammill',
      artist: 'Fren',
      album: 'All The Pretty Days',
      albumArtist: 'Fren',
      durationMs: 366_000,
      codec: 'flac',
      container: 'flac',
      mime: 'audio/flac',
      sampleRate: 48000,
      bitDepth: 24,
      channels: 2,
      bitrate: 1527,
      lossless: true,
      size: 69_879_429,
      relPath: 'Fren - All The Pretty Days.zip/01 Hammill.flac',
      path: '/path/to/Bandcamp/Fren - All The Pretty Days.zip/01 Hammill.flac',
      rgTrackGain: -6.5,
      genres: ['Progressive Rock'],
    };
    vi.stubGlobal(
      'fetch',
      vi.fn(() => Promise.resolve(new Response(JSON.stringify(track), { status: 200 }))),
    );
    const w = mount(FileInfoDialog, {
      props: { trackId: 5, title: 'Hammill' },
      global: { plugins: [createPinia(), [VueQueryPlugin, { queryClient: new QueryClient() }]] },
    });
    await flushPromises();
    const dl = w.get('[data-testid="file-info"]');
    const pairs = Object.fromEntries(
      dl.findAll('dt').map((dt, i) => [dt.text(), dl.findAll('dd')[i]!.text()]),
    );
    expect(pairs).toMatchObject({
      File: '01 Hammill.flac',
      Location: track.path,
      Archive: 'Fren - All The Pretty Days.zip (played straight from the archive)',
      Format: 'FLAC in FLAC (audio/flac), lossless',
      Quality: '48 kHz · 24-bit · stereo',
      Bitrate: '1527 kbps',
      Duration: '6:06',
      Size: '66.6 MB',
      ReplayGain: 'track -6.50 dB',
      Genres: 'Progressive Rock',
    });
    expect(pairs).not.toHaveProperty('MusicBrainz');
    expect(w.findAll('button[aria-label^="Copy"]').map((b) => b.attributes('aria-label'))).toEqual([
      'Copy file',
      'Copy location',
    ]);
  });
});
