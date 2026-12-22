import defaultMdxComponents from 'fumadocs-ui/mdx';
import type { MDXComponents } from 'mdx/types';
import { BookOpen, Boxes, Plug, Waypoints } from 'lucide-react';

export function getMDXComponents(components?: MDXComponents) {
  return {
    ...defaultMdxComponents,
    BookOpen,
    Boxes,
    Plug,
    Waypoints,
    ...components,
  } satisfies MDXComponents;
}

export const useMDXComponents = getMDXComponents;

declare global {
  type MDXProvidedComponents = ReturnType<typeof getMDXComponents>;
}
