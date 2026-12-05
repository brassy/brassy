<script setup lang="ts">
import { onBeforeUnmount, onMounted } from 'vue';
import LoadingSpinner from '@/components/common/LoadingSpinner.vue';
import SoloistStatus from '@/components/spotify/SoloistStatus.vue';
import SpotifyDevices from '@/components/spotify/SpotifyDevices.vue';
import SpotifyNowPlaying from '@/components/spotify/SpotifyNowPlaying.vue';
import { useSpotifyStore } from '@/stores/spotify';

const spotify = useSpotifyStore();
let unwatch: (() => void) | undefined;
onMounted(() => (unwatch = spotify.watch('page')));
onBeforeUnmount(() => unwatch?.());
</script>

<template>
  <div class="space-y-8 p-4 md:p-8">
    <h1 class="text-2xl font-semibold tracking-tight">Spotify</h1>
    <p v-if="spotify.error" class="text-sm text-red-600 dark:text-red-400" role="alert">
      The app's Spotify service didn't answer: {{ spotify.error }}
    </p>
    <LoadingSpinner v-if="!spotify.state && !spotify.error" />
    <template v-if="spotify.state">
      <SpotifyNowPlaying />
      <!-- Before the first device list, the error shows in the Devices section instead. -->
      <p
        v-if="spotify.account?.error && !spotify.devicesLoading"
        class="text-sm text-red-600 dark:text-red-400"
      >
        {{ spotify.account.error }}
      </p>
      <SpotifyDevices
        v-if="spotify.account?.connected"
        :devices="spotify.devices"
        :loading="spotify.devicesLoading"
        :error="spotify.account.error"
      />
      <section v-else aria-labelledby="spotify-account-heading">
        <h2 id="spotify-account-heading" class="mb-2 text-lg font-semibold">Spotify account</h2>
        <p class="text-sm text-zinc-500">
          Connect your Spotify account to see and control what plays on it, on any device such as
          the WiiM, and to move playback between them.
          <RouterLink :to="{ name: 'settings', hash: '#spotify' }" class="underline"
            >Spotify settings</RouterLink
          >
        </p>
      </section>
      <SoloistStatus
        :status="spotify.state.soloist"
        :listed="!!spotify.account?.connected && spotify.devices.some((d) => d.soloist)"
      />
    </template>
  </div>
</template>
