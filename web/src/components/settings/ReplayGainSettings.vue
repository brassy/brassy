<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed } from 'vue';
import { api } from '@/api/client';
import type { ReplayGain } from '@/api/types';
import { useAuthStore } from '@/stores/auth';
import { useToastsStore } from '@/stores/toasts';

// ReplayGain's mode, preamp and clipping guard; shown once the server reports them.
const qc = useQueryClient();
const toasts = useToastsStore();
const auth = useAuthStore();
const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
const rg = computed(() => settings.data.value?.replayGain);
const rgModes: { value: ReplayGain['mode']; label: string }[] = [
  { value: 'off', label: 'Off' },
  { value: 'track', label: 'Track' },
  { value: 'album', label: 'Album' },
  { value: 'auto', label: 'Auto' },
];

async function setReplayGain(change: Partial<ReplayGain>) {
  if (!rg.value) return;
  try {
    const s = await api.setReplayGain({ ...rg.value, ...change });
    qc.setQueryData(['settings'], s);
  } catch (e) {
    toasts.error(e);
  }
}
function setPreamp(e: Event) {
  const v = Number((e.target as HTMLInputElement).value);
  if (Number.isFinite(v)) setReplayGain({ preamp: Math.max(-15, Math.min(15, v)) });
}
</script>

<template>
  <section v-if="rg">
    <h2 class="mb-3 text-lg font-semibold">ReplayGain</h2>
    <p class="mb-3 text-xs text-zinc-500">
      Evens out loudness using the ReplayGain tags in your files. Applies to Squeezelite players and
      this browser, from the next track on; UPnP players play without it. Auto uses album gain, or
      track gain while the queue is shuffled.
    </p>
    <fieldset
      :disabled="!auth.isAdmin"
      class="flex flex-wrap gap-2"
      role="radiogroup"
      aria-label="ReplayGain mode"
    >
      <button
        v-for="m in rgModes"
        :key="m.value"
        class="btn-outline"
        role="radio"
        :aria-checked="rg.mode === m.value"
        :class="{ 'ring-2 ring-accent': rg.mode === m.value }"
        @click="setReplayGain({ mode: m.value })"
      >
        {{ m.label }}
      </button>
    </fieldset>
    <div class="mt-3 flex flex-wrap items-center gap-x-6 gap-y-2 text-sm">
      <label class="flex items-center gap-2">
        <span class="text-zinc-500">Preamp</span>
        <input
          type="number"
          min="-15"
          max="15"
          step="0.5"
          :value="rg.preamp"
          :disabled="!auth.isAdmin || rg.mode === 'off'"
          class="w-20 rounded-lg border border-zinc-300 bg-transparent px-2 py-1 text-right disabled:opacity-50 dark:border-zinc-700"
          @change="setPreamp"
        />
        <span class="text-zinc-500">dB</span>
      </label>
      <label class="flex items-center gap-2">
        <input
          type="checkbox"
          :checked="rg.preventClipping"
          :disabled="!auth.isAdmin || rg.mode === 'off'"
          class="accent-accent"
          @change="setReplayGain({ preventClipping: ($event.target as HTMLInputElement).checked })"
        />
        Prevent clipping
      </label>
    </div>
  </section>
</template>
