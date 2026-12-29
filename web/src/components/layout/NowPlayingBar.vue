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
import ExplicitBadge from '@/components/common/ExplicitBadge.vue';
import FormatBadge from '@/components/common/FormatBadge.vue';
import IconButton from '@/components/common/IconButton.vue';
import SliderBar from '@/components/common/SliderBar.vue';
import SpotifyAlbumLink from '@/components/spotify/SpotifyAlbumLink.vue';
import SpotifyArtists from '@/components/spotify/SpotifyArtists.vue';
import SpotifyLogo from '@/components/spotify/SpotifyLogo.vue';
import { useHeld } from '@/composables/useHeld';
import { useNowPlayingSource } from '@/composables/useNowPlayingSource';
import { useSpotifyBrowse } from '@/composables/useSpotifyBrowse';
import { formatDuration } from '@/lib/format';

// Brassy's selected player, or Spotify while it is what most recently started playing.
const src = useNowPlayingSource();
const m = computed(() => src.state.value);
const preview = ref<number | null>(null);
const formatVolume = (v: number) => `${Math.round(v)}%`;
const duration = computed(() => m.value.durationMs);
const reconnecting = computed(() => m.value.reconnecting);
// Loading covers starting a track and moving playback to another player.
const loading = computed(() => m.value.loading);
// Most loads finish within a few tens of milliseconds (skipping to the next track), so the
// spinner only shows once a load has taken a while; a brief one would just flicker.
const spinnerDelay = 400;
const loadingSince = ref(0);
watch(loading, (l) => (loadingSince.value = l ? Date.now() : 0), { immediate: true });
const busy = computed(
  () => (loading.value && m.value.clock - loadingSince.value >= spinnerDelay) || reconnecting.value,
);

// Hold what the user chose until the player confirms it, so controls don't jump back.
const clock = computed(() => m.value.clock);
const same = <T>(a: T, b: T) => a === b;
// A player that is loading is about to play, so it shows the pause button.
const playing = useHeld(
  () => m.value.playing || loading.value || reconnecting.value,
  (v) => v,
  same,
  clock,
);
const volume = useHeld(
  () => m.value.volume ?? 0,
  (v) => v,
  same,
  clock,
);
const position = useHeld(
  () => m.value.positionMs,
  // While playing, the target keeps moving forward from the moment of the seek.
  (target, at, now) =>
    Math.min(target + (m.value.playing ? now - at : 0), duration.value || Infinity),
  (server, expected) => Math.abs(server - expected) < 2000,
  clock,
);
const shownPos = computed(() => preview.value ?? position.value.value);

// Spotify's track opens what it plays from, in place of a search on the Spotify page. A click
// with a modifier key or another button doesn't follow the link (RouterLink leaves it to the
// browser), so it opens nothing here.
const browse = useSpotifyBrowse();
function openPlayer(e: MouseEvent) {
  if (e.metaKey || e.ctrlKey || e.shiftKey || e.altKey || e.button !== 0) return;
  if (m.value.kind === 'spotify') browse.openPlaying();
}

// A value held for one source must not show on the other.
watch(
  () => m.value.kind,
  () => {
    playing.clear();
    volume.clear();
    position.clear();
  },
);

function toggle() {
  playing.hold(!playing.value.value);
  void src.toggle();
}
function seek(ms: number) {
  position.hold(ms);
  void src.seek(ms);
}
function setVolume(v: number) {
  volume.hold(Math.round(v));
  void src.setVolume(v);
}
</script>

<template>
  <div
    class="grid grid-cols-[1fr_auto] items-center gap-x-4 border-t border-zinc-200 bg-white/95 px-3 py-2 backdrop-blur md:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_minmax(0,1fr)] md:px-4 dark:border-zinc-800 dark:bg-zinc-950/95"
    aria-label="Now playing"
    role="region"
  >
    <div class="flex min-w-0 items-center gap-3">
      <RouterLink
        :to="m.to"
        class="shrink-0"
        aria-label="Open the player page"
        tabindex="-1"
        @click="openPlayer"
      >
        <CoverArt
          :src="m.kind === 'spotify' ? m.coverUrl : undefined"
          :artwork-id="m.kind === 'spotify' ? undefined : (m.artworkId ?? undefined)"
          :artwork-version="m.artworkVersion"
          :size="64"
          class="w-12 shrink-0"
          alt=""
        />
      </RouterLink>
      <div class="min-w-0">
        <div class="flex items-center gap-1.5">
          <RouterLink
            :to="m.to"
            class="block min-w-0 truncate text-sm font-medium"
            @click="openPlayer"
            >{{ m.title ?? 'Nothing playing' }}</RouterLink
          >
          <ExplicitBadge v-if="m.linked?.track.explicit" />
        </div>
        <p v-if="m.linked" class="truncate text-xs text-zinc-500" data-testid="np-subtitle">
          <SpotifyArtists :names="m.linked.track.artists ?? []" :uris="m.linked.track.artistUris" />
          <template v-if="m.linked.track.album">
            · <SpotifyAlbumLink :track="m.linked.track" /></template
          >{{ m.linked.suffix }}
        </p>
        <RouterLink v-else :to="m.to" class="block truncate text-xs text-zinc-500">{{
          m.subtitle
        }}</RouterLink>
      </div>
      <component
        :is="m.linked.track.url ? 'a' : 'span'"
        v-if="m.linked"
        :href="m.linked.track.url || undefined"
        :target="m.linked.track.url ? '_blank' : undefined"
        :rel="m.linked.track.url ? 'noopener noreferrer' : undefined"
        :title="m.linked.track.url ? 'Open in Spotify' : undefined"
        class="shrink-0"
        data-testid="np-spotify"
      >
        <SpotifyLogo icon />
      </component>
      <span v-if="m.badge" class="hidden shrink-0 lg:block">
        <FormatBadge :label="m.badge.label" :hires="m.badge.hires" />
      </span>
    </div>

    <div class="flex flex-col items-center gap-1">
      <div class="flex items-center gap-1">
        <IconButton
          class="hidden md:inline-flex"
          size="sm"
          label="Shuffle"
          :disabled="m.disabled || m.held"
          :active="m.shuffle"
          @click="src.toggleShuffle()"
        >
          <Shuffle class="h-4 w-4" aria-hidden="true" />
        </IconButton>
        <IconButton
          class="hidden sm:inline-flex"
          label="Previous track"
          :disabled="m.disabled || m.held"
          @click="src.previous()"
        >
          <SkipBack class="h-5 w-5 fill-current" aria-hidden="true" />
        </IconButton>
        <IconButton
          :label="reconnecting ? 'Reconnecting' : playing.value.value ? 'Pause' : 'Play'"
          :disabled="m.disabled"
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
        <IconButton label="Next track" :disabled="m.disabled || m.held" @click="src.next()">
          <SkipForward class="h-5 w-5 fill-current" aria-hidden="true" />
        </IconButton>
        <IconButton
          class="hidden md:inline-flex"
          size="sm"
          :label="`Repeat: ${m.repeat}`"
          :disabled="m.disabled || m.held"
          :active="m.repeat !== 'off'"
          @click="src.cycleRepeat()"
        >
          <Repeat1 v-if="m.repeat === 'one'" class="h-4 w-4" aria-hidden="true" />
          <Repeat v-else class="h-4 w-4" aria-hidden="true" />
        </IconButton>
      </div>
      <div
        class="hidden w-full items-center gap-2 text-xs text-zinc-500 tabular-nums transition-opacity md:flex"
        :class="{ 'opacity-40': reconnecting }"
        :title="reconnecting ? 'Reconnecting to Brassy' : undefined"
      >
        <span class="w-10 text-right">{{ formatDuration(shownPos) }}</span>
        <SliderBar
          :value="shownPos"
          :max="duration"
          label="Seek"
          :format="formatDuration"
          :disabled="!m.canSeek"
          @preview="preview = $event"
          @change="seek"
        />
        <span class="w-10">{{ formatDuration(duration) }}</span>
      </div>
    </div>

    <div class="hidden items-center justify-end gap-2 md:flex">
      <IconButton
        v-if="m.canMute"
        size="sm"
        :label="m.muted ? 'Unmute' : 'Mute'"
        :disabled="m.disabled"
        @click="src.toggleMute()"
      >
        <VolumeX v-if="m.muted" class="h-4 w-4" aria-hidden="true" />
        <Volume2 v-else class="h-4 w-4" aria-hidden="true" />
      </IconButton>
      <!-- Same box and colour as the mute button, so a change of source doesn't move the volume. -->
      <span
        v-else
        class="inline-flex h-8 w-8 shrink-0 items-center justify-center text-zinc-600 dark:text-zinc-300"
      >
        <Volume2 class="h-4 w-4" aria-hidden="true" />
      </span>
      <div class="w-28 shrink-0">
        <SliderBar
          :value="volume.value.value"
          :max="100"
          label="Volume"
          :format="formatVolume"
          :disabled="m.volume === null || m.disabled"
          @change="setVolume"
        />
      </div>
      <RouterLink :to="{ name: 'queue' }" class="btn-icon" aria-label="Queue">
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
