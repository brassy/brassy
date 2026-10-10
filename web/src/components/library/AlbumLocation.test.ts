import { mount, RouterLinkStub } from '@vue/test-utils';
import { createPinia } from 'pinia';
import { describe, expect, it } from 'vite-plus/test';
import AlbumLocation from './AlbumLocation.vue';

const folder = (dir: string) => ({
  rootId: 3,
  rootName: 'Bandcamp',
  dir,
  path: `/path/to/Bandcamp/${dir}`,
});

function mountWith(folders: ReturnType<typeof folder>[]) {
  return mount(AlbumLocation, {
    props: { folders, sizeBytes: 783_243_984, fileCount: 6 },
    global: { plugins: [createPinia()], stubs: { RouterLink: RouterLinkStub } },
  });
}

describe('AlbumLocation', () => {
  it('shows one folder as links into the folder browser', () => {
    const w = mountWith([folder('Fren - All The Pretty Days.zip')]);
    const links = w.findAllComponents(RouterLinkStub);
    expect(links.map((l) => l.text())).toEqual(['Bandcamp', 'Fren - All The Pretty Days']);
    expect(links[1]!.props('to')).toEqual({
      name: 'folders',
      params: { path: ['3', 'Fren - All The Pretty Days.zip'] },
    });
    expect(w.get('li').attributes('title')).toBe(
      '/path/to/Bandcamp/Fren - All The Pretty Days.zip',
    );
    expect(w.find('[aria-label="Zip archive"]').exists()).toBe(true);
    expect(w.text()).toContain('747.0 MB · 6 files');
  });

  it('folds several folders until asked', async () => {
    const w = mountWith([folder('A'), folder('B/C')]);
    expect(w.findAll('li')).toHaveLength(0);
    await w.get('button[aria-expanded]').trigger('click');
    expect(w.findAll('li')).toHaveLength(2);
    expect(w.get('button[aria-expanded]').text()).toBe('2 folders');
  });
});
