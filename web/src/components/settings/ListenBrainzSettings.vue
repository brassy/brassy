<script setup lang="ts">
import { useQuery, useQueryClient } from '@tanstack/vue-query';
import { computed, ref } from 'vue';
import { api } from '@/api/client';
import { useAuthStore } from '@/stores/auth';
import { useToastsStore } from '@/stores/toasts';

// ListenBrainz scrobbling: whom plays are sent as, and the token an admin sets or clears.
const qc = useQueryClient();
const toasts = useToastsStore();
const auth = useAuthStore();
const settings = useQuery({ queryKey: ['settings'], queryFn: api.settings });
const lb = computed(() => settings.data.value?.listenBrainz);
const lbToken = ref('');
const lbSaving = ref(false);

async function setListenBrainzToken(token: string) {
  lbSaving.value = true;
  try {
    qc.setQueryData(['settings'], await api.setListenBrainzToken(token));
    lbToken.value = '';
  } catch (e) {
    toasts.error(e);
  } finally {
    lbSaving.value = false;
  }
}
</script>

<template>
  <section v-if="lb">
    <h2 class="mb-3 text-lg font-semibold">ListenBrainz</h2>
    <p class="mb-3 text-xs text-zinc-500">
      Sends every play to ListenBrainz, from players, this browser and Subsonic apps. Plays made
      while it can't be reached are sent later. Turn off scrobbling in your Subsonic apps to avoid
      counting their plays twice.
    </p>
    <div v-if="lb.enabled" class="flex flex-wrap items-center gap-3 text-sm">
      <span v-if="lb.error">
        Not sending plays as <strong>{{ lb.user }}</strong>
      </span>
      <span v-else>
        Sending plays as <strong>{{ lb.user }}</strong>
      </span>
      <button
        v-if="auth.isAdmin"
        class="btn-outline"
        :disabled="lbSaving"
        @click="setListenBrainzToken('')"
      >
        Disconnect
      </button>
    </div>
    <p v-if="lb.error" class="mt-2 text-sm text-red-600 dark:text-red-400" role="alert">
      {{ lb.error }}. Plays are kept until you set a new token.
    </p>
    <form
      v-if="auth.isAdmin && (!lb.enabled || lb.error)"
      class="mt-3 flex flex-wrap gap-2"
      @submit.prevent="setListenBrainzToken(lbToken)"
    >
      <input
        v-model="lbToken"
        type="password"
        autocomplete="off"
        placeholder="User token"
        aria-label="ListenBrainz user token"
        class="field-pill min-w-0 flex-1"
      />
      <button class="btn-outline" type="submit" :disabled="lbSaving || !lbToken.trim()">
        Connect
      </button>
    </form>
    <p v-if="auth.isAdmin && !lb.enabled" class="mt-2 text-xs text-zinc-500">
      Find your token at
      <a
        href="https://listenbrainz.org/settings/"
        target="_blank"
        rel="noopener noreferrer"
        class="underline"
        >listenbrainz.org/settings</a
      >.
    </p>
    <p v-else-if="!auth.isAdmin && !lb.enabled" class="text-sm text-zinc-500">Off.</p>
  </section>
</template>
