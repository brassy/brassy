import { createRouter, createWebHistory } from 'vue-router';
import HomeView from '@/views/HomeView.vue';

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
    { path: '/settings', name: 'settings', component: () => import('@/views/SettingsView.vue') },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('@/views/NotFoundView.vue'),
    },
  ],
  scrollBehavior: () => {
    document.getElementById('main-scroll')?.scrollTo({ top: 0 });
    return false;
  },
});
