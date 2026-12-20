<script setup lang="ts">
import PageHeader from '@/components/common/PageHeader.vue';
import AboutSettings from '@/components/settings/AboutSettings.vue';
import AppearanceSettings from '@/components/settings/AppearanceSettings.vue';
import LibrarySettings from '@/components/settings/LibrarySettings.vue';
import ListenBrainzSettings from '@/components/settings/ListenBrainzSettings.vue';
import MusicFoldersSettings from '@/components/settings/MusicFoldersSettings.vue';
import ProtocolsSettings from '@/components/settings/ProtocolsSettings.vue';
import ReplayGainSettings from '@/components/settings/ReplayGainSettings.vue';
import SpotifySettings from '@/components/spotify/SpotifySettings.vue';
import { desktopPlayerId } from '@/lib/desktop';
import { spotifyOnly } from '@/lib/spotifyOnly';
import { useAuthStore } from '@/stores/auth';

const auth = useAuthStore();
const inApp = desktopPlayerId() !== null;
</script>

<template>
  <div class="max-w-3xl space-y-10 p-4 md:p-8">
    <PageHeader title="Settings" />
    <template v-if="spotifyOnly">
      <p class="text-sm text-zinc-500">
        The other settings are the Brassy server's: they show once the app connects to it.
      </p>
      <SpotifySettings />
      <AppearanceSettings />
    </template>
    <template v-else>
      <p v-if="!auth.isAdmin" class="text-sm text-zinc-500">
        Only an admin can change the library and playback settings.
      </p>
      <MusicFoldersSettings />
      <LibrarySettings />
      <ReplayGainSettings />
      <ListenBrainzSettings />
      <SpotifySettings v-if="inApp" />
      <AppearanceSettings />
      <ProtocolsSettings />
      <AboutSettings v-if="auth.isAdmin" />
    </template>
  </div>
</template>
