import React, { useEffect, useRef, useState } from "react";
import useDocusaurusContext from "@docusaurus/useDocusaurusContext";

/**
 * "Ask AI" — floating launcher + DOCKED side panel that embeds the real
 * FluxRT premium chat in an iframe.
 *
 * The panel now mounts `/embed/chat`, which runs the `fluxrt-docs` agent:
 * it greps and reads these very docs to answer, and cites the page it took the
 * answer from. The key in the URL is what tells FluxRT which app to run and
 * whose quota to bill — see `customFields.askAiKey`.
 *
 * Cursor-style behaviour: opening does not overlay a modal — it docks a panel
 * on the right and pushes the page content left (and collapses the docs
 * sidebar to give the content its width back). That layout shift lives in
 * custom.css, keyed off `html[data-askai="open"]`; this component only toggles
 * that attribute, owns the panel chrome, syncs the theme, and lazily mounts
 * the iframe on first open (kept after, so reopening is instant).
 *
 * The panel is deliberately NOT the `embed.js` widget: that one floats over the
 * page, while these docs dock and reflow around it. Everything else the widget
 * gained — conversation resumed across visits, "new conversation", the domain
 * allowlist on the key — lives inside `/embed/chat` itself and applies here
 * without any wiring.
 */

/**
 * Where the chat is served from.
 *
 * `override` (customFields.embedBase, from FLUXRT_EMBED_BASE) wins, so the
 * panel can be pointed at a web app running on any port — without it, testing a
 * change to the embed meant the docs could only ever talk to whatever happened
 * to occupy port 3000.
 */
function embedBase(override?: string): string {
  if (override) return `${override.replace(/\/+$/, "")}/embed/chat`;
  if (typeof window === "undefined") return "https://fluxrt.dev/embed/chat";
  const h = window.location.hostname;
  if (h === "localhost" || h === "127.0.0.1") {
    return "http://localhost:3000/embed/chat";
  }
  return "https://fluxrt.dev/embed/chat";
}

function useDocTheme(): "light" | "dark" {
  const [theme, setTheme] = useState<"light" | "dark">("dark");
  useEffect(() => {
    const read = () =>
      setTheme(
        document.documentElement.getAttribute("data-theme") === "light"
          ? "light"
          : "dark",
      );
    read();
    const obs = new MutationObserver(read);
    obs.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ["data-theme"],
    });
    return () => obs.disconnect();
  }, []);
  return theme;
}

const EASE = "cubic-bezier(0.22, 1, 0.36, 1)";

/** Header icons: no box, no fill, no shadow — the glyph alone, and only its
 *  colour reacts. The 28px hit area stays for touch; it is never painted. */
const iconBtn: React.CSSProperties = {
  width: 28,
  height: 28,
  padding: 0,
  border: "none",
  background: "none",
  color: "var(--digi-text-muted)",
  cursor: "pointer",
  display: "inline-flex",
  alignItems: "center",
  justifyContent: "center",
  transition: "color 150ms ease",
};

const iconSvg = {
  width: 16,
  height: 16,
  viewBox: "0 0 24 24",
  fill: "none",
  stroke: "currentColor",
  strokeWidth: 1.5,
  strokeLinecap: "round",
  strokeLinejoin: "round",
  "aria-hidden": true,
} as const;

/** FluxRT's own mark, drawing itself. Kept in step with
 *  `src/components/ds/ribbon-loader.tsx` in the web app; SMIL so it needs no
 *  stylesheet of its own. */
const D_MARK = "M34 96 L34 24 L60 24 A36 36 0 0 1 60 96 Z";

function RibbonLoader({ size = 64 }: { size?: number }) {
  return (
    <span
      role="status"
      aria-label="Chargement"
      style={{ display: "inline-grid", placeItems: "center", color: "var(--digi-text-bright)" }}
    >
      <svg width={size} height={size} viewBox="15 10 100 100" aria-hidden>
        <path d={D_MARK} pathLength={100} fill="none" stroke="currentColor"
          strokeOpacity={0.18} strokeWidth={21} strokeLinecap="round" strokeLinejoin="round" />
        <path d={D_MARK} pathLength={100} fill="none" stroke="currentColor"
          strokeWidth={21} strokeLinecap="round" strokeLinejoin="round" strokeDasharray="0 100">
          <animate attributeName="stroke-dasharray" dur="1.4s" repeatCount="indefinite"
            keyTimes="0;0.5;0.75;1" values="0 100;60 100;60 100;60 100"
            calcMode="spline" keySplines="0.35 0 0.15 1;0 0 1 1;0 0 1 1" />
          <animate attributeName="opacity" dur="1.4s" repeatCount="indefinite"
            keyTimes="0;0.5;0.75;1" values="1;1;1;0" />
        </path>
      </svg>
    </span>
  );
}

/**
 * Panel width — shared with the stylesheet, not duplicated.
 *
 * `--askai-width` already drove the page's padding so the article gets out of
 * the way; the panel used to hardcode 440px beside it. Both now read the one
 * variable, so dragging the edge moves the panel and reflows the docs in the
 * same frame.
 *
 * Below 996px the panel overlays instead of pushing (see custom.css) and takes
 * the full width, so there is nothing to drag.
 */
const W_MIN = 340;
const W_DEFAULT = 440;
const W_STORE = "fluxrt-askai-width";
const DOCK_MIN_VIEWPORT = 997;

/**
 * Room the navbar needs on the left of the panel.
 *
 * Docusaurus folds its navbar into a hamburger on VIEWPORT width, but the panel
 * squeezes the content with `padding-right` — the viewport never changes, so
 * the navbar keeps its full row and its items start overlapping. Measured: on a
 * 1440px screen they collide once the article drops under ~740px. Bounding the
 * drag is what keeps a reader from dragging the docs into a visible mess.
 */
const NAV_MIN = 820;

function clampWidth(px: number): number {
  const vw = window.innerWidth;
  // Never bound tighter than the width the panel has always had, or a small
  // desktop would end up with a narrower panel than before it could be dragged.
  const max = Math.max(W_DEFAULT, Math.min(Math.round(vw * 0.75), vw - NAV_MIN));
  return Math.max(W_MIN, Math.min(px, max));
}

export default function AskAi() {
  const [open, setOpen] = useState(false);
  const theme = useDocTheme();
  const frameRef = useRef<HTMLIFrameElement>(null);
  const { siteConfig } = useDocusaurusContext();
  const key = (siteConfig.customFields?.askAiKey as string) || "";
  const base = embedBase((siteConfig.customFields?.embedBase as string) || "");

  /**
   * The frame URL, frozen at first open — and the lazy-mount latch in one.
   *
   * The theme used to live in this URL and be re-read on every render, so
   * toggling the docs between light and dark rebuilt the src, reloaded the
   * frame, and threw away whatever the reader was in the middle of asking. It
   * seeds the first paint only; changes travel over postMessage below.
   */
  const [src, setSrc] = useState<string | null>(null);
  const [ready, setReady] = useState(false);
  useEffect(() => {
    if (open && src === null) {
      setSrc(`${base}?key=${encodeURIComponent(key)}&theme=${theme}&page=1`);
    }
  }, [open, src, key, theme, base]);

  /**
   * Whether the chat currently holds a conversation.
   *
   * The chat announces it on every change. Without this the "new conversation"
   * button would sit there on an empty panel, offering to discard nothing.
   */
  const [hasSession, setHasSession] = useState(false);
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      if (e.source !== frameRef.current?.contentWindow) return;
      const d = e.data as { type?: string; sessionId?: string | null } | null;
      if (d?.type === "fluxrt:embed-session") setHasSession(!!d.sessionId);
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, []);

  /**
   * Start a fresh conversation.
   *
   * The control lives out here, in the panel's own header, next to Close — the
   * chat exposes the command and owns none of the chrome, so this header and
   * the widget's both drive it the same way.
   */
  const newConversation = () => {
    frameRef.current?.contentWindow?.postMessage(
      { type: "fluxrt:new-session" },
      new URL(base).origin,
    );
  };

  /**
   * Let the agent see, and act on, the documentation page itself.
   *
   * The panel is not the embed.js widget, so it answers the chat's requests
   * itself — which is the proof that the relay is a contract and not a quirk of
   * one loader. The code that touches the DOM is fetched on first use, never on
   * page load: a reader who only reads should not download it.
   */
  useEffect(() => {
    if (!open) return;
    const origin = new URL(base).origin;
    let ctl: Promise<{ snapshot: () => unknown; act: (a: unknown) => Promise<unknown> }> | null = null;
    const load = () => {
      if (ctl) return ctl;
      ctl = new Promise((resolve, reject) => {
        const w = window as unknown as { __fluxrtPage?: never };
        if (w.__fluxrtPage) return resolve(w.__fluxrtPage);
        const s = document.createElement("script");
        s.src = origin + "/embed-page.js";
        s.async = true;
        s.onload = () => (w.__fluxrtPage ? resolve(w.__fluxrtPage) : reject(new Error("page control did not load")));
        s.onerror = () => reject(new Error("page control could not be fetched"));
        document.head.appendChild(s);
      });
      return ctl;
    };

    const onMessage = (e: MessageEvent) => {
      if (e.source !== frameRef.current?.contentWindow) return;
      const d = e.data as { type?: string; request?: { id: string; do: string; action?: unknown } } | null;
      if (d?.type !== "fluxrt:page-request" || !d.request) return;
      const req = d.request;
      const reply = (payload: Record<string, unknown>) => {
        payload.id = req.id;
        frameRef.current?.contentWindow?.postMessage(
          { type: "fluxrt:page-response", response: payload }, origin,
        );
      };
      load()
        .then((c) => (req.do === "act" ? c.act(req.action) : c.snapshot()))
        .then((r) => reply(r as Record<string, unknown>))
        .catch((err) => reply({ error: String(err?.message || err) }));
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [open, base]);

  // Carry the docs' own light/dark into the chat, without touching the frame's
  // URL. The chat applies it in place; the conversation stays where it was.
  useEffect(() => {
    const w = frameRef.current?.contentWindow;
    if (!w) return;
    w.postMessage({ type: "fluxrt:theme", theme }, new URL(base).origin);
  }, [theme, base]);

  /**
   * Restore the reader's width, then keep the CSS variable in step.
   *
   * Read in an effect, never during render: Docusaurus server-renders this and
   * touching localStorage there would break hydration.
   */
  const [width, setWidth] = useState(W_DEFAULT);
  useEffect(() => {
    try {
      const saved = Number(window.localStorage.getItem(W_STORE));
      if (Number.isFinite(saved) && saved >= W_MIN) setWidth(clampWidth(saved));
    } catch {
      /* storage off - the default width is fine */
    }
  }, []);
  useEffect(() => {
    document.documentElement.style.setProperty("--askai-width", `${width}px`);
  }, [width]);

  /** Drag the panel's inner edge. Pointer capture keeps the drag alive when
   *  the cursor outruns the 8px target; the frame is made inert so it cannot
   *  swallow the pointer mid-drag. */
  const startResize = (e: React.PointerEvent<HTMLDivElement>) => {
    e.preventDefault();
    const grip = e.currentTarget;
    grip.setPointerCapture(e.pointerId);
    document.documentElement.setAttribute("data-askai-resizing", "1");
    if (frameRef.current) frameRef.current.style.pointerEvents = "none";
    const move = (ev: PointerEvent) => setWidth(clampWidth(window.innerWidth - ev.clientX));
    const done = () => {
      grip.removeEventListener("pointermove", move);
      grip.removeEventListener("pointerup", done);
      grip.removeEventListener("pointercancel", done);
      document.documentElement.removeAttribute("data-askai-resizing");
      if (frameRef.current) frameRef.current.style.pointerEvents = "";
      setWidth((w) => {
        try {
          window.localStorage.setItem(W_STORE, String(w));
        } catch {
          /* storage off - the width just will not survive the visit */
        }
        return w;
      });
    };
    grip.addEventListener("pointermove", move);
    grip.addEventListener("pointerup", done);
    grip.addEventListener("pointercancel", done);
  };

  // A window that shrinks past the drag range must not leave the panel wider
  // than the viewport it now has to fit in.
  const [canResize, setCanResize] = useState(false);
  useEffect(() => {
    const onResize = () => {
      setWidth((w) => clampWidth(w));
      setCanResize(window.innerWidth >= DOCK_MIN_VIEWPORT);
    };
    onResize();
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);

  // Drive the page-shift (push content + collapse sidebar) via a root attr.
  useEffect(() => {
    const root = document.documentElement;
    if (open) root.setAttribute("data-askai", "open");
    else root.removeAttribute("data-askai");
    const onKey = (e: KeyboardEvent) => e.key === "Escape" && setOpen(false);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      root.removeAttribute("data-askai");
    };
  }, [open]);

  // No key, no widget: an "Ask AI" button that opens a panel saying the key is
  // missing is worse than no button at all. Placed after every hook so the
  // hook order stays fixed across renders.
  if (!key) return null;

  return (
    <>
      {/* Launcher — always mounted, fades/scales out when the panel opens */}
      <button
        type="button"
        onClick={() => setOpen(true)}
        aria-label="Ask AI"
        style={{
          position: "fixed",
          right: 20,
          bottom: 20,
          zIndex: 1000,
          display: "inline-flex",
          alignItems: "center",
          gap: 8,
          height: 44,
          padding: "0 18px",
          borderRadius: 999,
          border: "none",
          cursor: "pointer",
          fontSize: 14,
          fontWeight: 600,
          background: "var(--digi-accent)",
          color: "var(--digi-on-accent)",
          boxShadow: "0 10px 30px -10px var(--digi-glow)",
          opacity: open ? 0 : 1,
          transform: open ? "scale(0.9) translateY(6px)" : "scale(1)",
          pointerEvents: open ? "none" : "auto",
          transition: `opacity 200ms ease, transform 240ms ${EASE}`,
        }}
      >
        <span aria-hidden style={{ fontSize: 15 }}>
          ✦
        </span>
        Ask AI
      </button>

      {/* Docked panel — slides in from the right, in sync with the page shift */}
      <aside
        role="dialog"
        aria-label="Ask AI"
        aria-hidden={!open}
        style={{
          position: "fixed",
          top: 0,
          right: 0,
          zIndex: 1000,
          height: "100svh",
          width: "min(var(--askai-width, 440px), 100vw)",
          display: "flex",
          flexDirection: "column",
          background: "var(--digi-bg)",
          borderLeft: "1px solid var(--digi-border)",
          boxShadow: "-20px 0 60px -34px rgba(0,0,0,0.55)",
          transform: open ? "translateX(0)" : "translateX(100%)",
          transition: `transform 320ms ${EASE}`,
          willChange: "transform",
          pointerEvents: open ? "auto" : "none",
        }}
      >
        {/* Drag edge. Hidden where the panel overlays instead of pushing:
            there it is already the full width, so there is nothing to widen. */}
        {canResize && (
          <div
            onPointerDown={startResize}
            role="separator"
            aria-orientation="vertical"
            aria-label="Resize panel"
            style={{
              position: "absolute",
              left: -3,
              top: 0,
              width: 8,
              height: "100%",
              zIndex: 2,
              cursor: "ew-resize",
              touchAction: "none",
            }}
          />
        )}
        <div
          style={{
            display: "flex",
            alignItems: "center",
            gap: 10,
            padding: "12px 14px",
            borderBottom: "1px solid var(--digi-border)",
          }}
        >
          <span aria-hidden style={{ color: "var(--digi-accent)", fontSize: 15 }}>
            ✦
          </span>
          <span
            style={{
              fontSize: 14,
              fontWeight: 600,
              color: "var(--digi-text-bright)",
            }}
          >
            Ask AI
          </span>
          {hasSession && (
            <button
              type="button"
              onClick={newConversation}
              aria-label="New conversation"
              title="New conversation"
              style={{ ...iconBtn, marginLeft: "auto" }}
              onMouseEnter={(e) => (e.currentTarget.style.color = "var(--digi-text-bright)")}
              onMouseLeave={(e) => (e.currentTarget.style.color = "var(--digi-text-muted)")}
            >
              <svg {...iconSvg}>
                <path d="M12 3H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2v-7" />
                <path d="M18.4 2.6a1.9 1.9 0 0 1 2.7 2.7l-9 9-3.6 .9 .9-3.6z" />
              </svg>
            </button>
          )}
          <button
            type="button"
            onClick={() => setOpen(false)}
            aria-label="Close"
            title="Close"
            style={{ ...iconBtn, marginLeft: hasSession ? 0 : "auto" }}
            onMouseEnter={(e) => (e.currentTarget.style.color = "var(--digi-text-bright)")}
            onMouseLeave={(e) => (e.currentTarget.style.color = "var(--digi-text-muted)")}
          >
            <svg {...iconSvg}>
              <path d="M18 6 6 18M6 6l12 12" />
            </svg>
          </button>
        </div>
        {/* The chat draws its own loader once its document exists; until then
            the panel had nothing at all. Same mark, same size, same place, so
            the handover is invisible rather than looking like two loads. */}
        <div style={{ flex: 1, position: "relative", minHeight: 0 }}>
          {!ready && (
            <div
              style={{
                position: "absolute", inset: 0, display: "grid",
                placeItems: "center", background: "var(--digi-bg)",
              }}
            >
              <RibbonLoader />
            </div>
          )}
          {src && (
            <iframe
              ref={frameRef}
              title="Ask the FluxRT docs"
              src={src}
              allow="microphone; clipboard-write"
              onLoad={() => setReady(true)}
              style={{ width: "100%", height: "100%", border: "none", display: "block" }}
            />
          )}
        </div>
      </aside>
    </>
  );
}
