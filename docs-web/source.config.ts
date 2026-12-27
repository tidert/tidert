import { defineConfig } from 'fumadocs-mdx/config';
import { remarkMdxMermaid } from 'fumadocs-core/mdx-plugins';
import { remarkClip } from './lib/remark-clip';

export default defineConfig({
  mdxOptions: {
    remarkPlugins: (plugins) => [remarkMdxMermaid, remarkClip, ...plugins],
    remarkImageOptions: { useImport: false },
    rehypeCodeOptions: {
      themes: { light: 'github-light', dark: 'github-dark-dimmed' },
      fallbackLanguage: 'text',
    },
  },
});
