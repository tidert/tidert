import React, {useCallback, useEffect, useRef, useState} from 'react';
import clsx from 'clsx';
import {translate} from '@docusaurus/Translate';
import {useCodeBlockContext} from '@docusaurus/theme-common/internal';
import Container from '@theme/CodeBlock/Container';
import Title from '@theme/CodeBlock/Title';
import Content from '@theme/CodeBlock/Content';
import styles from './styles.module.css';

async function writeClipboard(text) {
  try {
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    /* fall through */
  }
  if (typeof document === 'undefined') {
    return false;
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-9999px';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    ta.setSelectionRange(0, text.length);
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

function CopyButton({code}) {
  const [copied, setCopied] = useState(false);
  const timer = useRef(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const onCopy = useCallback(() => {
    void writeClipboard(code).then((ok) => {
      if (!ok) {
        return;
      }
      setCopied(true);
      timer.current = window.setTimeout(() => setCopied(false), 1200);
    });
  }, [code]);

  const label = copied
    ? translate({
        id: 'theme.CodeBlock.copied',
        message: 'Copied',
        description: 'The copied button label on code blocks',
      })
    : translate({
        id: 'theme.CodeBlock.copy',
        message: 'Copy',
        description: 'The copy button label on code blocks',
      });

  return (
    <button
      type="button"
      className={styles.copyBtn}
      onClick={onCopy}
      aria-label={translate({
        id: 'theme.CodeBlock.copyButtonAriaLabel',
        message: 'Copy code to clipboard',
        description: 'The ARIA label for copy code blocks button',
      })}>
      {label}
    </button>
  );
}

/**
 * Simple top toolbar: filename/lang on the left, Copy on the right.
 * No Docusaurus Buttons / BrowserOnly / absolute overlay — those drifted
 * far from the code block.
 */
export default function CodeBlockLayout({className}) {
  const {metadata} = useCodeBlockContext();
  const label = metadata.title || metadata.language || 'code';
  return (
    <Container as="div" className={clsx(className, metadata.className)}>
      <div className={styles.toolbar}>
        <span className={styles.label}>
          <Title>{label}</Title>
        </span>
        <CopyButton code={metadata.code} />
      </div>
      <div className={styles.body}>
        <Content />
      </div>
    </Container>
  );
}
