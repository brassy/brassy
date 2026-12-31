import { useQueryClient } from '@tanstack/vue-query';
import { api } from '@/api/client';
import type { StarKind } from '@/api/types';
import { refetchesOnLibraryChange } from '@/lib/queries';
import { useToastsStore } from '@/stores/toasts';

/** Stars and rates library items, then refreshes every view that may show them. */
export function useAnnotations() {
  const queryClient = useQueryClient();
  const toasts = useToastsStore();

  async function run(fn: () => Promise<void>, failure: string): Promise<boolean> {
    try {
      await fn();
      void queryClient.invalidateQueries({ predicate: refetchesOnLibraryChange });
      return true;
    } catch {
      toasts.push(failure, 'error');
      return false;
    }
  }

  return {
    setStarred: (kind: StarKind, id: number, starred: boolean) =>
      run(
        () => api.setStarred(kind, id, starred),
        starred ? 'Could not add to favourites' : 'Could not remove from favourites',
      ),
    setRating: (kind: StarKind, id: number, rating: number) =>
      run(() => api.setRating(kind, id, rating), 'Could not save the rating'),
  };
}
