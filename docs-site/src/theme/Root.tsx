import React from "react";
import BrowserOnly from "@docusaurus/BrowserOnly";
import AskAi from "@site/src/components/AskAi";

/**
 * Swizzled Root — wraps the whole app so the floating "Ask AI" widget is
 * present on every page. Rendered client-only (it needs window + an iframe).
 */
export default function Root({ children }: { children: React.ReactNode }) {
  return (
    <>
      {children}
      {/* Client-only: it needs window and mounts an iframe. Renders nothing
          unless customFields.askAiKey is set, so an unconfigured build simply
          has no widget. */}
      <BrowserOnly>{() => <AskAi />}</BrowserOnly>
    </>
  );
}
