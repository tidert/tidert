type Node = { type: string; url?: string; alt?: string | null; children?: Node[] };

function walk(node: Node) {
  node.children?.forEach((child, i, siblings) => {
    if (child.type === 'image' && child.url?.endsWith('.mp4')) {
      siblings[i] = {
        type: 'mdxJsxTextElement',
        name: 'Clip',
        attributes: [
          { type: 'mdxJsxAttribute', name: 'src', value: child.url },
          { type: 'mdxJsxAttribute', name: 'alt', value: child.alt ?? '' },
        ],
        children: [],
      } as Node;
      return;
    }
    walk(child);
  });
}

export function remarkClip() {
  return (tree: Node) => walk(tree);
}
