<script setup lang="ts">
import { computed } from 'vue';
import type { Track } from '@/api/types';
import CopyButton from '@/components/common/CopyButton.vue';
import { archiveName } from '@/lib/archive';
import { formatBytes, formatDuration } from '@/lib/format';

/** A track's file and audio details, as in File info and on the now-playing page. */
const props = defineProps<{ track: Track }>();

function gain(db: number | undefined): string | undefined {
  return db === undefined ? undefined : `${db > 0 ? '+' : ''}${db.toFixed(2)} dB`;
}

/** Rows to show, with the ones worth copying marked; empty values are left out. */
const rows = computed(() => {
  const t = props.track;
  const file = t.relPath?.split('/').pop();
  const archive = archiveName(t.relPath);
  const quality = [
    t.sampleRate ? `${(t.sampleRate / 1000).toString()} kHz` : '',
    t.bitDepth ? `${t.bitDepth}-bit` : '',
    t.channels
      ? t.channels === 1
        ? 'mono'
        : t.channels === 2
          ? 'stereo'
          : `${t.channels} channels`
      : '',
  ]
    .filter(Boolean)
    .join(' · ');
  const all: [string, string | undefined][] = [
    ['File', file],
    ['Location', t.path],
    ['Archive', archive ? `${archive} (played straight from the archive)` : undefined],
    [
      'Format',
      `${t.codec.toUpperCase()} in ${t.container.toUpperCase()} (${t.mime})${t.lossless ? ', lossless' : ''}`,
    ],
    ['Quality', quality || undefined],
    ['Bitrate', t.bitrate ? `${t.bitrate} kbps` : undefined],
    ['Duration', formatDuration(t.durationMs)],
    ['Size', formatBytes(t.size)],
    ['Modified', t.fileModifiedAt ? new Date(t.fileModifiedAt * 1000).toLocaleString() : undefined],
    [
      'ReplayGain',
      [
        gain(t.rgTrackGain) && `track ${gain(t.rgTrackGain)}`,
        gain(t.rgAlbumGain) && `album ${gain(t.rgAlbumGain)}`,
      ]
        .filter(Boolean)
        .join(' · ') || undefined,
    ],
    ['Genres', t.genres?.join(', ') || undefined],
    ['Plays', t.playCount ? String(t.playCount) : undefined],
    ['MusicBrainz', t.mbid || undefined],
  ];
  const copyable = new Set(['File', 'Location', 'MusicBrainz']);
  return all
    .filter((r): r is [string, string] => !!r[1])
    .map(([label, value]) => ({ label, value, copy: copyable.has(label) }));
});
</script>

<template>
  <dl class="grid grid-cols-[max-content_1fr] gap-x-4 gap-y-2 text-sm" data-testid="file-info">
    <template v-for="r in rows" :key="r.label">
      <dt class="text-zinc-500">{{ r.label }}</dt>
      <dd class="flex min-w-0 items-start gap-1">
        <span
          class="min-w-0 flex-1 break-words select-text"
          :class="{
            'font-mono text-xs leading-5 break-all':
              r.label === 'Location' || r.label === 'MusicBrainz',
          }"
          >{{ r.value }}</span
        >
        <CopyButton v-if="r.copy" :text="r.value" :label="r.label.toLowerCase()" class="-my-0.5" />
      </dd>
    </template>
  </dl>
</template>
