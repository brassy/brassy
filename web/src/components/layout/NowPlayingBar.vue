<script setup lang="ts">
import {
  ListMusic,
  LoaderCircle,
  Pause,
  Play,
  Repeat,
  Repeat1,
  Shuffle,
  SkipBack,
  SkipForward,
  Volume2,
  VolumeX,
} from '@lucide/vue';
import { computed, ref, watch } from 'vue';
import CoverArt from '@/components/common/CoverArt.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import IconButton from '@/components/common/IconButton.vue';
import SliderBar from '@/components/common/SliderBar.vue';
import { useHeld } from '@/composables/useHeld';
import { usePlayback } from '@/composables/usePlayback';
import { useReconnecting } from '@/composables/useReconnecting';
import { formatDuration, formatQuality, isHiRes } from '@/lib/format';
import { usePlayerStore } from '@/stores/player';

const player = usePlayerStore();
const pb = usePlayback();
const s = computed(() => player.session);
const t = computed(() => player.track);
const preview = ref<number | null>(null);
const formatVolume = (v: number) => `${Math.round(v)}%`;
const duration = computed(() => player.durationMs);
const reconnecting = useReconnecting();
// Loading covers starting a track and moving playback to another player.
const loading = computed(() => s.value?.state === 'loading');
// Most loads finish within a few tens of milliseconds (skipping to the next track), so the
// spinner only shows once a load has taken a while; a brief one would just flicker.
const spinnerDelay = 400;
const loadingSince = ref(0);
watch(loading, (l) => (loadingSince.value = l ? Date.now() : 0), { immediate: true });
const busy = computed(
  () => (loading.value && player.now - loadingSince.value >= spinnerDelay) || reconnecting.value,
);

// Hold what the user chose until the player confirms it, so controls don't jump back.
const clock = computed(() => player.now);
const same = <T>(a: T, b: T) => a === b;
// A player that is loading is about to play, so it shows the pause button.
const playing = useHeld(
  () => player.playing || loading.value || reconnecting.value,
  (v) => v,
  same,
  clock,
);
const volume = useHeld(
  () => Math.max(0, s.value?.volume ?? 0),
  (v) => v,
  same,
  clock,
);
const position = useHeld(
  () => player.positionMs,
  // While playing, the target keeps moving forward from the moment of the seek.
  (target, at, now) =>
    Math.min(target + (player.playing ? now - at : 0), duration.value || Infinity),
  (server, expected) => Math.abs(server - expected) < 2000,
  clock,
);
const shownPos = computed(() => preview.value ?? position.value.value);

function toggle() {
  playing.hold(!playing.value.value);
  void pb.toggle();
}
function seek(ms: number) {
  position.hold(ms);
  void pb.seek(ms);
}
function setVolume(v: number) {
  volume.hold(Math.round(v));
  void pb.setVolume(v);
}
</script>

<template>
  <div
    class="grid grid-cols-[1fr_auto] items-center gap-x-4 border-t border-zinc-200 bg-white/95 px-3 py-2 backdrop-blur md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_minmax(0,1fr)] md:px-4 dark:border-zinc-800 dark:bg-zinc-950/95"
    aria-label="Now playing"
    role="region"
  >
    <RouterLink :to="{ name: 'now-playing' }" class="flex min-w-0 items-center gap-3">
      <CoverArt :artwork-id="t?.artwork?.id" :size="64" class="w-12 shrink-0" alt="" />
      <div class="min-w-0">
        <p class="truncate text-sm font-medium">{{ t?.title ?? 'Nothing playing' }}</p>
        <p class="truncate text-xs text-zinc-500">
          {{ t?.artist }}
          <template v-if="player.external"> · playing from another app</template>
          <template v-else-if="s?.detached"> · another app took over this player</template>
          <template v-else-if="s && !s.online && t"> · player offline</template>
        </p>
      </div>
      <span v-if="t" class="hidden shrink-0 lg:block">
        <FormatBadge :label="formatQuality(t)" :hires="isHiRes(t)" />
      </span>
    </RouterLink>

    <div class="flex flex-col items-center gap-1">
      <div class="flex items-center gap-1">
        <IconButton
          class="hidden md:inline-flex"
          size="sm"
          label="Shuffle"
          :disabled="reconnecting"
          :active="s?.shuffle"
          @click="pb.toggleShuffle()"
        >
          <Shuffle class="h-4 w-4" aria-hidden="true" />
        </IconButton>
        <IconButton
          class="hidden sm:inline-flex"
          label="Previous track"
          :disabled="reconnecting"
          @click="pb.previous()"
        >
          <SkipBack class="h-5 w-5 fill-current" aria-hidden="true" />
        </IconButton>
        <IconButton
          :label="reconnecting ? 'Reconnecting' : playing.value.value ? 'Pause' : 'Play'"
          :disabled="reconnecting"
          size="lg"
          class="bg-zinc-900 text-white hover:bg-zinc-700 dark:bg-zinc-100 dark:text-zinc-900 dark:hover:bg-white"
          :aria-busy="busy"
          @click="toggle"
        >
          <LoaderCircle
            v-if="busy"
            class="h-5 w-5 animate-spin text-white dark:text-zinc-900"
            aria-hidden="true"
          />
          <Pause
            v-else-if="playing.value.value"
            class="h-5 w-5 fill-current text-white dark:text-zinc-900"
            aria-hidden="true"
          />
          <Play
            v-else
            class="h-5 w-5 fill-current text-white dark:text-zinc-900"
            aria-hidden="true"
          />
        </IconButton>
        <IconButton label="Next track" :disabled="reconnecting" @click="pb.next()">
          <SkipForward class="h-5 w-5 fill-current" aria-hidden="true" />
        </IconButton>
        <IconButton
          class="hidden md:inline-flex"
          size="sm"
          :label="`Repeat: ${s?.repeat ?? 'off'}`"
          :disabled="reconnecting"
          :active="s?.repeat !== 'off' && !!s"
          @click="pb.cycleRepeat()"
        >
          <Repeat1 v-if="s?.repeat === 'one'" class="h-4 w-4" aria-hidden="true" />
          <Repeat v-else class="h-4 w-4" aria-hidden="true" />
        </IconButton>
      </div>
      <div
        class="hidden w-full items-center gap-2 text-xs text-zinc-500 tabular-nums transition-opacity md:flex"
        :class="{ 'opacity-40': reconnecting }"
        :title="reconnecting ? 'Reconnecting to musicd' : undefined"
      >
        <span class="w-10 text-right">{{ formatDuration(shownPos) }}</span>
        <SliderBar
          :value="shownPos"
          :max="duration"
          label="Seek"
          :format="formatDuration"
          :disabled="!!player.external || reconnecting"
          @preview="preview = $event"
          @change="seek"
        />
        <span class="w-10">{{ formatDuration(duration) }}</span>
      </div>
    </div>

    <div class="hidden items-center justify-end gap-2 md:flex">
      <IconButton
        size="sm"
        :label="s?.muted ? 'Unmute' : 'Mute'"
        :disabled="reconnecting"
        @click="pb.toggleMute()"
      >
        <VolumeX v-if="s?.muted" class="h-4 w-4" aria-hidden="true" />
        <Volume2 v-else class="h-4 w-4" aria-hidden="true" />
      </IconButton>
      <div class="w-28">
        <SliderBar
          :value="volume.value.value"
          :max="100"
          label="Volume"
          :format="formatVolume"
          :disabled="!s || s.volume < 0 || reconnecting"
          @change="setVolume"
        />
      </div>
      <RouterLink
        :to="{ name: 'queue' }"
        class="inline-flex h-8 w-8 items-center justify-center rounded-full hover:bg-zinc-500/15"
        aria-label="Queue"
      >
        <ListMusic class="h-4 w-4" aria-hidden="true" />
      </RouterLink>
    </div>

    <div class="col-span-2 md:hidden">
      <div class="h-0.5 w-full bg-zinc-500/20">
        <div
          class="h-full bg-accent"
          :style="{ width: duration ? `${(shownPos / duration) * 100}%` : '0' }"
        />
      </div>
    </div>
  </div>
</template>
