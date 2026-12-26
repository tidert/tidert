import { Outlet, useLocation } from 'react-router-dom';
import { useState, useSyncExternalStore, type CSSProperties } from 'react';
import { CommandPalette } from '@/components/admin/CommandPalette';
import { SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar';
import { SidebarResizeHandle, useSidebarWidth } from '@/components/admin/SidebarResize';
import { AppSidebar, groups } from './AppSidebar';
import { Moon, Search, Sun } from 'lucide-react';
import { setTheme, storedTheme, subscribeTheme, type Theme } from '@/lib/theme';
import { HeaderSlotsContext } from './HeaderSlots';

function useSection() {
  const { pathname } = useLocation();
  let best: { title: string; url: string; icon: typeof Search } | null = null;
  for (const g of groups) {
    for (const item of g.items) {
      const hit = item.url === '/' ? pathname === '/' : pathname === item.url || pathname.startsWith(item.url + '/');
      if (hit && (!best || item.url.length > best.url.length)) best = item;
    }
  }
  return best;
}

function ThemeToggle() {
  const theme = useSyncExternalStore(subscribeTheme, storedTheme);
  const next: Theme = theme === 'dark' ? 'light' : 'dark';
  return (
    <button
      type="button"
      onClick={() => setTheme(next)}
      aria-label={next === 'dark' ? 'Switch to dark mode' : 'Switch to light mode'}
      title={next === 'dark' ? 'Dark mode' : 'Light mode'}
      className="grid h-8 w-8 place-items-center rounded-md border border-border text-muted-foreground hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      {theme === 'dark' ? <Sun className="h-3.5 w-3.5" /> : <Moon className="h-3.5 w-3.5" />}
    </button>
  );
}

export default function AdminLayout() {
  const section = useSection();
  const [crumb, setCrumb] = useState<HTMLElement | null>(null);
  const [actions, setActions] = useState<HTMLElement | null>(null);
  const [sidebarWidth, setSidebarWidth] = useSidebarWidth();
  return (
    <HeaderSlotsContext.Provider value={{ section: section?.title, crumb, actions }}>
    <SidebarProvider style={{ "--sidebar-width": `${sidebarWidth}px` } as CSSProperties}>
      <div className="flex min-h-screen w-full bg-background">
        <AppSidebar resize={<SidebarResizeHandle width={sidebarWidth} onWidth={setSidebarWidth} />} />

        <div className="flex min-w-0 flex-1 flex-col">
          <header className="sticky top-0 z-30 flex h-12 items-center gap-2 border-b border-border/70 bg-background/85 px-3 backdrop-blur-md sm:gap-3 sm:px-4">
            <SidebarTrigger className="text-muted-foreground hover:text-foreground" />
            <nav aria-label="Breadcrumb" className="flex min-w-0 items-center gap-2 text-[13px] font-medium text-foreground">
              {section && (
                <>
                  <section.icon className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                  <span className="truncate">{section.title}</span>
                </>
              )}
              <span ref={setCrumb} className="flex min-w-0 items-center gap-2" />
            </nav>
            <div className="ml-auto flex shrink-0 items-center gap-1.5 sm:gap-2">
              <div ref={setActions} className="flex shrink-0 items-center gap-1.5 sm:gap-2 [&>div]:flex-nowrap [&_button]:shrink-0 [&_a]:shrink-0" />
              <div title="Operational" aria-label="Operational" className="hidden h-8 shrink-0 items-center sm:flex gap-2 rounded-md border border-border px-2.5 text-[13px] text-muted-foreground">
                <span className="dot-pulse text-success" />
                <span className="hidden text-foreground md:inline">Operational</span>
              </div>
              <ThemeToggle />
            </div>
          </header>

          <CommandPalette />
          <main className="flex-1 overflow-auto">
            <Outlet />
          </main>
        </div>
      </div>
    </SidebarProvider>
    </HeaderSlotsContext.Provider>
  );
}
