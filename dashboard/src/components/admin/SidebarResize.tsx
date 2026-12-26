import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from "react";
import { useSidebar } from "@/components/ui/sidebar";

const KEY = "tide.sidebar.width";
export const SIDEBAR_DEFAULT = 256;
export const SIDEBAR_MIN = 200;
export const SIDEBAR_MAX = 400;

const clamp = (w: number) => Math.min(SIDEBAR_MAX, Math.max(SIDEBAR_MIN, Math.round(w)));

function stored(): number {
  try {
    const v = Number(localStorage.getItem(KEY));
    return Number.isFinite(v) && v > 0 ? clamp(v) : SIDEBAR_DEFAULT;
  } catch {
    return SIDEBAR_DEFAULT;
  }
}

export function useSidebarWidth() {
  const [width, setWidthState] = useState(stored);
  const setWidth = useCallback((w: number) => {
    const next = clamp(w);
    setWidthState(next);
    try {
      localStorage.setItem(KEY, String(next));
    } catch {
      return;
    }
  }, []);
  return [width, setWidth] as const;
}

export function SidebarResizeHandle({ width, onWidth }: { width: number; onWidth: (w: number) => void }) {
  const { state, isMobile } = useSidebar();
  const start = useRef<{ x: number; w: number; moved: boolean } | null>(null);
  const lastTap = useRef(0);
  const [dragging, setDragging] = useState(false);

  useEffect(() => {
    if (!dragging) return;
    document.body.dataset.sidebarResizing = "";
    return () => {
      delete document.body.dataset.sidebarResizing;
    };
  }, [dragging]);

  if (isMobile || state === "collapsed") return null;

  const onPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    e.currentTarget.setPointerCapture(e.pointerId);
    start.current = { x: e.clientX, w: width, moved: false };
    setDragging(true);
  };
  const onPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!start.current) return;
    if (Math.abs(e.clientX - start.current.x) > 2) start.current.moved = true;
    if (start.current.moved) onWidth(start.current.w + e.clientX - start.current.x);
  };
  const end = (e: PointerEvent<HTMLDivElement>) => {
    if (!start.current) return;
    e.currentTarget.releasePointerCapture(e.pointerId);
    const tap = !start.current.moved;
    start.current = null;
    if (tap) {
      const now = e.timeStamp;
      if (now - lastTap.current < 400) {
        onWidth(SIDEBAR_DEFAULT);
        lastTap.current = 0;
      } else lastTap.current = now;
    }
    setDragging(false);
  };
  const onKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.shiftKey ? 48 : 16;
    if (e.key === "ArrowLeft") onWidth(width - step);
    else if (e.key === "ArrowRight") onWidth(width + step);
    else if (e.key === "Home") onWidth(SIDEBAR_MIN);
    else if (e.key === "End") onWidth(SIDEBAR_MAX);
    else return;
    e.preventDefault();
  };

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label="Resize the menu"
      aria-valuemin={SIDEBAR_MIN}
      aria-valuemax={SIDEBAR_MAX}
      aria-valuenow={width}
      tabIndex={0}
      title="Drag to resize, double-click to reset"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={end}
      onPointerCancel={end}
      onKeyDown={onKeyDown}
      className="group/resize absolute inset-y-0 -right-1.5 z-20 hidden w-3 cursor-col-resize touch-none outline-none md:block"
    >
      <span
        aria-hidden
        className={
          "absolute inset-y-0 left-1/2 w-px -translate-x-1/2 transition-colors " +
          (dragging ? "bg-primary" : "bg-transparent group-hover/resize:bg-primary/60 group-focus-visible/resize:bg-primary")
        }
      />
    </div>
  );
}
