import fs from 'node:fs';
import path from 'node:path';
import type { ComponentProps } from 'react';
import defaultMdxComponents from 'fumadocs-ui/mdx';
import type { MDXComponents } from 'mdx/types';
import { BookOpen, Boxes, Plug, Waypoints } from 'lucide-react';
import { Mermaid } from '@/components/mermaid';
import { Endpoint } from '@/components/endpoint';
import { TypeTable } from 'fumadocs-ui/components/type-table';

type ImgProps = Omit<ComponentProps<'img'>, 'src'> & { src?: unknown };

function themed(src: string) {
  const dark = src.replace(/\.(webp|png|jpg|mp4)$/, '-dark.$1');
  return dark !== src && src.startsWith('/') && fs.existsSync(path.join(process.cwd(), 'public', dark)) ? dark : null;
}

function Video({ src, alt, className }: { src: string; alt?: string; className?: string }) {
  return (
    <video src={src} aria-label={alt} title={alt} autoPlay muted loop playsInline preload="metadata" className={`my-6 h-auto max-w-full rounded-lg ${className ?? ''}`} />
  );
}

function Clip({ src, alt }: { src: string; alt?: string }) {
  const dark = themed(src);
  if (!dark) return <Video src={src} alt={alt} />;
  return (
    <>
      <Video src={src} alt={alt} className="dark:hidden" />
      <Video src={dark} alt={alt} className="hidden dark:block" />
    </>
  );
}

function ThemedImage({ src, className, alt, ...rest }: ImgProps) {
  if (typeof src !== 'string') return <defaultMdxComponents.img src={src as never} className={className} alt={alt} {...rest} />;
  const url = src;
  const dark = themed(url);
  if (!dark) return <img src={url} alt={alt} loading="lazy" decoding="async" className={className} {...rest} />;
  return (
    <>
      <img src={url} alt={alt} loading="lazy" decoding="async" className={`${className ?? ''} dark:hidden`} {...rest} />
      <img src={dark} alt={alt} loading="lazy" decoding="async" className={`${className ?? ''} hidden dark:block`} {...rest} />
    </>
  );
}

export function getMDXComponents(components?: MDXComponents) {
  return {
    ...defaultMdxComponents,
    img: ThemedImage,
    Clip,
    BookOpen,
    Mermaid,
    Endpoint,
    TypeTable,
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
