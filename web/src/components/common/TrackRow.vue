<script setup lang="ts">
import { AudioLines } from '@lucide/vue';
import CoverArt from '@/components/common/CoverArt.vue';
import ExplicitBadge from '@/components/common/ExplicitBadge.vue';

// One row of a track list, in the library and on Spotify: a lead (the track's number, or with
// cover set its thumbnail), the title with an optional subtitle, extras from the default slot,
// the duration and the actions slot. The current track is in the accent colour with a playing
// marker in its lead, or before the title when the lead is a cover, which nothing is drawn over.
// play is emitted by the lead when playLabel is set, or by the title when titleLabel is; the lead
// slot replaces the number column's content, and the handle slot comes before the lead.
const props = withDefaults(
  defineProps<{
    title: string;
    /** The title's tooltip; the title itself by default. */
    tooltip?: string;
    number?: number | string;
    cover?: { artworkId?: number; artworkVersion?: string; src?: string | null };
    current?: boolean;
    durationText?: string;
    /** The lead's play button label; without it the lead is not a button. */
    playLabel?: string;
    /** The title's play button label; without it the title is plain text. */
    titleLabel?: string;
    titleTestid?: string;
    disabled?: boolean;
    /** Marks the title as explicit. */
    explicit?: boolean;
    hover?: boolean;
  }>(),
  { hover: true },
);
const emit = defineEmits<{ play: [] }>();
</script>

<template>
  <li
    class="group relative flex items-center gap-3 rounded-lg px-2 py-1.5"
    :class="{ 'text-accent': current, 'hover:bg-zinc-500/10': hover }"
    :aria-current="current ? 'true' : undefined"
  >
    <slot name="handle" />
    <component
      :is="playLabel ? 'button' : 'span'"
      v-if="cover"
      :type="playLabel ? 'button' : undefined"
      class="relative w-10 shrink-0"
      :aria-label="playLabel"
      @click="playLabel && emit('play')"
    >
      <CoverArt
        :artwork-id="cover.artworkId"
        :artwork-version="cover.artworkVersion"
        :src="cover.src"
        :size="64"
        alt=""
      />
    </component>
    <component
      :is="playLabel ? 'button' : 'span'"
      v-else
      :type="playLabel ? 'button' : undefined"
      class="relative w-8 shrink-0 text-right text-sm text-zinc-500 tabular-nums"
      :aria-label="playLabel"
      @click="playLabel && emit('play')"
    >
      <slot name="lead">
        <AudioLines v-if="current" class="ml-auto h-4 w-4 text-accent" aria-hidden="true" />
        <template v-else>
          <span :class="{ 'group-hover:hidden': playLabel }">{{ number }}</span>
          <span
            v-if="playLabel"
            class="hidden text-zinc-700 group-hover:inline dark:text-zinc-200"
            aria-hidden="true"
            >▶</span
          >
        </template>
      </slot>
    </component>
    <div class="min-w-0 flex-1">
      <div class="flex items-center gap-1.5">
        <AudioLines
          v-if="cover && current"
          class="h-4 w-4 shrink-0 text-accent"
          aria-hidden="true"
          data-testid="track-row-playing"
        />
        <button
          v-if="titleLabel"
          type="button"
          class="block min-w-0 truncate text-left text-sm"
          :class="{ 'w-full': !explicit }"
          :title="props.tooltip ?? title"
          :aria-label="titleLabel"
          :disabled="disabled"
          :data-testid="titleTestid"
          @click="emit('play')"
        >
          {{ title }}
        </button>
        <p v-else class="min-w-0 truncate text-sm" :title="props.tooltip ?? title">{{ title }}</p>
        <ExplicitBadge v-if="explicit" />
      </div>
      <p v-if="$slots.subtitle" class="truncate text-xs text-zinc-500">
        <slot name="subtitle" />
      </p>
    </div>
    <slot />
    <span
      v-if="durationText !== undefined"
      class="min-w-12 shrink-0 text-right text-sm text-zinc-500 tabular-nums"
      >{{ durationText }}</span
    >
    <slot name="actions" />
  </li>
</template>
