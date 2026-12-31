// A library or annotation change refetches everything but the queue, and the Spotify queries,
// which the local library doesn't affect and which cost Spotify API calls.
export const refetchesOnLibraryChange = (q: { queryKey: readonly unknown[] }) => {
  const key = q.queryKey[0];
  return key !== 'queue' && !(typeof key === 'string' && key.startsWith('spotify-'));
};
