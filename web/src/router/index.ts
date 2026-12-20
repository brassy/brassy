import { createRouter, createWebHistory } from 'vue-router';
import { desktopPlayerId } from '@/lib/desktop';
import { spotifyOnly, spotifyOnlyRoutes } from '@/lib/spotifyOnly';
import { authRedirect, useAuthStore } from '@/stores/auth';
import HomeView from '@/views/HomeView.vue';

declare module 'vue-router' {
  interface RouteMeta {
    /** Shown without the app's layout, such as the login page. */
    bare?: boolean;
    /** Only for admins when logins are on. */
    admin?: boolean;
  }
}

export const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: '/', name: 'home', component: HomeView },
    { path: '/albums', name: 'albums', component: () => import('@/views/AlbumsView.vue') },
    {
      path: '/albums/:id',
      name: 'album',
      component: () => import('@/views/AlbumView.vue'),
      props: true,
    },
    { path: '/artists', name: 'artists', component: () => import('@/views/ArtistsView.vue') },
    {
      path: '/artists/:id',
      name: 'artist',
      component: () => import('@/views/ArtistView.vue'),
      props: true,
    },
    { path: '/genres', name: 'genres', component: () => import('@/views/GenresView.vue') },
    {
      path: '/genres/:id',
      name: 'genre',
      component: () => import('@/views/GenreView.vue'),
      props: true,
    },
    {
      path: '/folders/:path(.*)*',
      name: 'folders',
      component: () => import('@/views/FoldersView.vue'),
    },
    { path: '/playlists', name: 'playlists', component: () => import('@/views/PlaylistsView.vue') },
    {
      path: '/playlists/:id',
      name: 'playlist',
      component: () => import('@/views/PlaylistView.vue'),
      props: true,
    },
    {
      path: '/favourites',
      name: 'favourites',
      component: () => import('@/views/FavouritesView.vue'),
    },
    { path: '/history', name: 'history', component: () => import('@/views/HistoryView.vue') },
    { path: '/search', name: 'search', component: () => import('@/views/SearchView.vue') },
    {
      path: '/now-playing',
      name: 'now-playing',
      component: () => import('@/views/NowPlayingView.vue'),
    },
    { path: '/queue', name: 'queue', component: () => import('@/views/QueueView.vue') },
    { path: '/devices', name: 'devices', component: () => import('@/views/DevicesView.vue') },
    {
      // The section is one of lib/spotifySections; none, or one it doesn't know, is the home.
      path: '/spotify/:section?',
      name: 'spotify',
      component: () => import('@/views/SpotifyView.vue'),
      // The page talks to the desktop app's own routes, which a browser doesn't have.
      beforeEnter: () => (desktopPlayerId() ? true : { name: 'home' }),
    },
    { path: '/settings', name: 'settings', component: () => import('@/views/SettingsView.vue') },
    { path: '/account', name: 'account', component: () => import('@/views/AccountView.vue') },
    {
      path: '/users',
      name: 'users',
      component: () => import('@/views/UsersView.vue'),
      meta: { admin: true },
    },
    {
      path: '/login',
      name: 'login',
      component: () => import('@/views/LoginView.vue'),
      meta: { bare: true },
    },
    {
      path: '/setup',
      name: 'setup',
      component: () => import('@/views/SetupView.vue'),
      meta: { bare: true },
    },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('@/views/NotFoundView.vue'),
    },
  ],
  // The page scrolls #main-scroll, not the window. A page given a #fragment scrolls to it once
  // its content has loaded, as Settings does for #spotify.
  scrollBehavior: (to) => {
    if (!to.hash) document.getElementById('main-scroll')?.scrollTo({ top: 0 });
    return false;
  },
});

router.beforeEach(async (to) => {
  if (spotifyOnly.value) {
    return spotifyOnlyRoutes.includes(String(to.name)) ? true : { name: 'spotify' };
  }
  const auth = useAuthStore();
  if (!auth.status) {
    try {
      await auth.load();
    } catch {
      return true; // Brassy is unreachable: let the page show its own errors
    }
  }
  return authRedirect(auth.status!, to) ?? true;
});
