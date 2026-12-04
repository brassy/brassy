<script setup lang="ts">
import {
  Disc3,
  ExternalLink,
  Pause,
  Play,
  Repeat,
  Repeat1,
  Shuffle,
  SkipBack,
  SkipForward,
  Volume2,
} from '@lucide/vue';
import { computed, ref } from 'vue';
import type { SpotifyRepeat } from '@/api/types';
import IconButton from '@/components/common/IconButton.vue';
import SliderBar from '@/components/common/SliderBar.vue';
import { useHeld } from '@/composables/useHeld';
import { formatDuration } from '@/lib/format';
import { useSpotifyStore } from '@/stores/spotify';
import { useToastsStore } from '@/stores/toasts';

const spotify = useSpotifyStore();
const toasts = useToastsStore();
const np = computed(() => spotify.nowPlaying);
const t = computed(() => np.value?.track ?? null);
const duration = computed(() => t.value?.durationMs ?? 0);
const preview = ref<number | null>(null);
const clock = computed(() => spotify.now);
const same = <T>(a: T, b: T) => a === b;
const formatVolume = (v: number) => `${Math.round(v)}%`;

// Hold what the user chose until a poll confirms it, so controls don't jump back.
const playing = useHeld(
  () => np.value?.playing ?? false,
  (v) => v,
  same,
  clock,
);
const position = useHeld(
  () => spotify.positionMs,
  (target, at, now) =>
    Math.min(target + (playing.value.value ? now - at : 0), duration.value || Infinity),
  (server, expected) => Math.abs(server - expected) < 2000,
  clock,
);
const volume = useHeld(
  () => np.value?.volume ?? 0,
  (v) => v,
  same,
  clock,
);
const shownPos = computed(() => preview.value ?? position.value.value);

const nextRepeat: Record<SpotifyRepeat, SpotifyRepeat> = {
  off: 'context',
  context: 'track',
  track: 'off',
};
const repeatLabel: Record<SpotifyRepeat, string> = {
  off: 'Repeat: off',
  context: 'Repeat: all',
  track: 'Repeat: track',
};

async function run(f: () => Promise<void>) {
  try {
    await f();
  } catch (e) {
    toasts.push(e instanceof Error ? e.message : String(e), 'error');
  }
}
function toggle() {
  const on = !playing.value.value;
  playing.hold(on);
  void run(on ? spotify.play : spotify.pause);
}
function seek(ms: number) {
  position.hold(ms);
  void run(() => spotify.seek(ms));
}
function setVolume(v: number) {
  volume.hold(Math.round(v));
  void run(() => spotify.setVolume(v));
}
</script>

<template>
  <section aria-label="Playing on Spotify" class="flex flex-col gap-5 sm:flex-row sm:items-center">
    <component
      :is="t?.url ? 'a' : 'div'"
      :href="t?.url || undefined"
      :target="t?.url ? '_blank' : undefined"
      :rel="t?.url ? 'noopener noreferrer' : undefined"
      :aria-label="t?.url ? `Open ${t.name} in Spotify` : undefined"
      class="block aspect-square w-40 shrink-0 overflow-hidden rounded-md bg-zinc-200 sm:w-48 dark:bg-zinc-800"
      data-testid="spotify-cover"
    >
      <img
        v-if="t?.coverUrl"
        :src="t.coverUrl"
        alt=""
        class="h-full w-full object-cover"
        referrerpolicy="no-referrer"
      />
      <div v-else class="flex h-full w-full items-center justify-center text-zinc-400">
        <Disc3 class="h-1/3 w-1/3" aria-hidden="true" />
      </div>
    </component>

    <div class="min-w-0 flex-1 space-y-3">
      <p class="text-xs text-zinc-500">
        Playing on Spotify<template v-if="np?.deviceName"> · {{ np.deviceName }}</template>
        <template v-if="np?.source === 'soloist'"> · Soloist</template>
      </p>
      <div v-if="t" class="min-w-0">
        <a
          v-if="t.url"
          :href="t.url"
          target="_blank"
          rel="noopener noreferrer"
          class="block truncate text-xl font-semibold hover:underline"
          >{{ t.name }}</a
        >
        <p v-else class="truncate text-xl font-semibold">{{ t.name }}</p>
        <p class="truncate text-sm text-zinc-500">
          {{ t.artists.join(', ') }}<template v-if="t.album"> · {{ t.album }}</template>
        </p>
        <a
          v-if="t.url"
          :href="t.url"
          target="_blank"
          rel="noopener noreferrer"
          class="mt-1 inline-flex items-center gap-1 text-xs text-zinc-500 hover:underline"
        >
          <ExternalLink class="h-3 w-3" aria-hidden="true" /> Open in Spotify
        </a>
      </div>
      <p v-else class="text-xl font-semibold">Nothing playing</p>

      <div class="flex items-center gap-2 text-xs text-zinc-500 tabular-nums">
        <span class="w-10 text-right">{{ formatDuration(shownPos) }}</span>
        <SliderBar
          :value="shownPos"
          :max="duration"
          label="Seek"
          :format="formatDuration"
          :disabled="!t"
          @preview="preview = $event"
          @change="seek"
        />
        <span class="w-10">{{ formatDuration(duration) }}</span>
      </div>

      <div class="flex flex-wrap items-center gap-1">
        <IconButton
          size="sm"
          label="Shuffle"
          :active="np?.shuffle"
          :disabled="!np"
          @click="run(() => spotify.setShuffle(!np?.shuffle))"
        >
          <Shuffle class="h-4 w-4" aria-hidden="true" />
        </IconButton>
        <IconButton label="Previous track" :disabled="!np" @click="run(spotify.previous)">
          <SkipBack class="h-5 w-5 fill-current" aria-hidden="true" />
        </IconButton>
        <IconButton
          :label="playing.value.value ? 'Pause' : 'Play'"
          size="lg"
          class="bg-zinc-900 text-white hover:bg-zinc-700 dark:bg-zinc-100 dark:text-zinc-900 dark:hover:bg-white"
          :disabled="!np"
          @click="toggle"
        >
          <Pause
            v-if="playing.value.value"
            class="h-5 w-5 fill-current text-white dark:text-zinc-900"
            aria-hidden="true"
          />
          <Play
            v-else
            class="h-5 w-5 fill-current text-white dark:text-zinc-900"
            aria-hidden="true"
          />
        </IconButton>
        <IconButton label="Next track" :disabled="!np" @click="run(spotify.next)">
          <SkipForward class="h-5 w-5 fill-current" aria-hidden="true" />
        </IconButton>
        <IconButton
          size="sm"
          :label="repeatLabel[np?.repeat ?? 'off']"
          :active="!!np && np.repeat !== 'off'"
          :disabled="!np"
          @click="run(() => spotify.setRepeat(nextRepeat[np?.repeat ?? 'off']))"
        >
          <Repeat1 v-if="np?.repeat === 'track'" class="h-4 w-4" aria-hidden="true" />
          <Repeat v-else class="h-4 w-4" aria-hidden="true" />
        </IconButton>
        <div class="ml-auto flex w-36 items-center gap-2">
          <Volume2 class="h-4 w-4 shrink-0 text-zinc-500" aria-hidden="true" />
          <SliderBar
            :value="volume.value.value"
            :max="100"
            label="Volume"
            :format="formatVolume"
            :disabled="!np || np.volume === null"
            @change="setVolume"
          />
        </div>
      </div>
    </div>
  </section>
</template>
