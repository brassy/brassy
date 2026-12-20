<script setup lang="ts">
import {
  ArrowDown,
  ArrowUp,
  EllipsisVertical,
  Heart,
  HeartOff,
  ListEnd,
  ListMinus,
  ListPlus,
} from '@lucide/vue';
import { computed, ref, watch } from 'vue';
import SpotifyAddToPlaylistDialog from '@/components/spotify/SpotifyAddToPlaylistDialog.vue';
import { usePopup } from '@/composables/usePopup';
import { useSpotifyLibrary } from '@/composables/useSpotifyLibrary';
import { useSpotifyStore } from '@/stores/spotify';

// The menu of one track or episode row: Add to queue, Save to or Remove from Liked Songs, and
// Add to playlist; on a row of a playlist the account can edit (edit set), also Remove from
// playlist, Move up and Move down, which the list carries out, disabled while an edit is busy.
// uri is the one every action uses (a relinked track's original), label names the row.
const props = defineProps<{
  uri: string;
  label: string;
  edit?: { first: boolean; last: boolean; busy: boolean };
}>();
const emit = defineEmits<{ remove: []; 'move-up': []; 'move-down': [] }>();
const spotify = useSpotifyStore();
const library = useSpotifyLibrary();
const picking = ref(false);
/** Whether the track is saved; null while Spotify is asked, and when it could not say. */
const saved = ref<boolean | null>(null);
const asking = ref(false);
const root = ref<HTMLElement>();
const button = ref<HTMLButtonElement>();
const { open, close, toggle } = usePopup(root, button);

// A local file has no Spotify id, and only a connected account can change its library.
const shown = computed(
  () => !!spotify.account?.connected && !props.uri.startsWith('spotify:local:'),
);
const isTrack = computed(() => props.uri.startsWith('spotify:track:'));
// Queueing goes to a device that takes commands, as playing does: with no account playback, the
// start device.
const canQueue = computed(
  () => !(spotify.accountIdle && !spotify.startDevice) && !spotify.nowPlaying?.restricted,
);

let asked = 0;
watch(open, (now) => {
  if (!now || !isTrack.value) return;
  const mine = ++asked;
  saved.value = null;
  asking.value = true;
  void library.isSaved(props.uri).then((s) => {
    if (mine !== asked) return;
    saved.value = s;
    asking.value = false;
  });
});
function queue() {
  close();
  void library.addToQueue(props.uri);
}
function pickPlaylist() {
  close();
  picking.value = true;
}
function toggleSaved() {
  const next = !saved.value;
  close();
  void library.setTrackSaved(props.uri, next);
}
</script>

<template>
  <div v-if="shown" ref="root" class="relative" data-row-menu>
    <button
      ref="button"
      type="button"
      class="inline-flex h-8 w-8 items-center justify-center rounded-full text-zinc-500 opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 hover:bg-zinc-500/15 focus-visible:opacity-100 aria-expanded:opacity-100 pointer-coarse:opacity-100"
      :aria-label="`More actions for ${label}`"
      aria-haspopup="menu"
      :aria-expanded="open"
      data-testid="spotify-row-menu"
      @click="toggle"
    >
      <EllipsisVertical class="h-4 w-4" aria-hidden="true" />
    </button>
    <div v-if="open" role="menu" class="menu-panel right-0 w-56">
      <button
        role="menuitem"
        class="menu-item"
        :disabled="!canQueue"
        data-testid="spotify-row-menu-queue"
        @click="queue"
      >
        <ListEnd class="h-4 w-4" aria-hidden="true" /> Add to queue
      </button>
      <button
        v-if="isTrack"
        role="menuitem"
        class="menu-item"
        :disabled="saved === null"
        data-testid="spotify-row-menu-save"
        @click="toggleSaved"
      >
        <component :is="saved ? HeartOff : Heart" class="h-4 w-4" aria-hidden="true" />
        {{ asking ? '…' : saved ? 'Remove from Liked Songs' : 'Save to Liked Songs' }}
      </button>
      <button
        role="menuitem"
        class="menu-item"
        data-testid="spotify-row-menu-playlist"
        @click="pickPlaylist"
      >
        <ListPlus class="h-4 w-4" aria-hidden="true" /> Add to playlist…
      </button>
      <template v-if="edit">
        <button
          role="menuitem"
          class="menu-item"
          :disabled="edit.busy"
          data-testid="spotify-row-menu-remove"
          @click="
            close(true);
            emit('remove');
          "
        >
          <ListMinus class="h-4 w-4" aria-hidden="true" /> Remove from playlist
        </button>
        <button
          role="menuitem"
          class="menu-item"
          :disabled="edit.first || edit.busy"
          data-testid="spotify-row-menu-up"
          @click="
            close(true);
            emit('move-up');
          "
        >
          <ArrowUp class="h-4 w-4" aria-hidden="true" /> Move up
        </button>
        <button
          role="menuitem"
          class="menu-item"
          :disabled="edit.last || edit.busy"
          data-testid="spotify-row-menu-down"
          @click="
            close(true);
            emit('move-down');
          "
        >
          <ArrowDown class="h-4 w-4" aria-hidden="true" /> Move down
        </button>
      </template>
    </div>
    <SpotifyAddToPlaylistDialog v-if="picking" :uri="uri" :label="label" @close="picking = false" />
  </div>
</template>
