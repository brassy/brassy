import { QueryClient, VueQueryPlugin } from '@tanstack/vue-query';
import { createPinia } from 'pinia';
import { createApp, watch } from 'vue';
import { setUnauthorizedHandler } from './api/client';
import App from './App.vue';
import { startEventsSocket, stopEventsSocket } from './composables/useEventsSocket';
import { openLinksInBrowser } from './lib/desktop';
import { loadSpotifyOnly, spotifyOnly } from './lib/spotifyOnly';
import { applyTheme } from './lib/theme';
import { router } from './router';
import { authRedirect, useAuthStore } from './stores/auth';
import { useToastsStore } from './stores/toasts';
import './styles/main.css';

applyTheme();
const queryClient = new QueryClient({
  defaultOptions: { queries: { staleTime: 60_000, refetchOnWindowFocus: false, retry: 1 } },
});
const app = createApp(App).use(createPinia()).use(router).use(VueQueryPlugin, { queryClient });

openLinksInBrowser((e) => useToastsStore().error(e));

const auth = useAuthStore();
// A 401 means the session ended (expired, signed out elsewhere, password changed): reload the
// status and let the router send the user to the login page, and back here afterwards.
setUnauthorizedHandler(() => {
  if (router.currentRoute.value.meta.bare) return;
  void auth
    .load()
    .catch(() => undefined)
    .then(() => {
      const to = auth.status && authRedirect(auth.status, router.currentRoute.value);
      if (to) void router.replace(to);
    });
});
// The event stream needs a login too: it runs exactly while the API may be used.
watch(
  () => auth.loggedIn,
  (ok) => {
    if (ok) startEventsSocket(queryClient);
    else {
      stopEventsSocket();
      queryClient.clear(); // nothing from the last user stays on screen
    }
  },
);
void loadSpotifyOnly().then(() => {
  app.mount('#app');
  // Brassy was unreachable at load, so nobody knows yet whether a login is needed: connect anyway,
  // and the socket finds out once Brassy answers.
  void router.isReady().then(() => {
    if (!auth.status && !spotifyOnly.value) startEventsSocket(queryClient);
  });
});
