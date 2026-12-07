import { Outlet, useLocation } from 'react-router-dom';
import { SidebarProvider, SidebarTrigger } from '@/components/ui/sidebar';
import { AppSidebar } from './AppSidebar';
import { Search } from 'lucide-react';

const titles: Record<string, { title: string; sub: string }> = {
  '/': { title: 'Overview', sub: 'Real-time gateway status across all providers' },
  '/providers': { title: 'Providers', sub: 'Configure upstream model providers' },
  '/credentials': { title: 'Credentials', sub: 'Manage API keys per provider' },
  '/models': { title: 'Models', sub: 'Define logical models exposed by the gateway' },
  '/routing': { title: 'Routing', sub: 'Bind each model to a provider + credential' },
  '/categories': { title: 'Credential Categories', sub: 'Tier credentials and tune per-tier failure policy' },
  '/plans': { title: 'Plans', sub: 'Tier definitions + which credential categories each plan can reach' },
};

export default function AdminLayout() {
  const { pathname } = useLocation();
  const meta = titles[pathname] ?? { title: 'Admin', sub: '' };

  return (
    <SidebarProvider>
      <div className="flex min-h-screen w-full bg-background">
        <AppSidebar />

        <div className="flex min-w-0 flex-1 flex-col">
          <header className="sticky top-0 z-30 flex h-14 items-center gap-3 border-b border-border bg-background/80 px-4 backdrop-blur-md">
            <SidebarTrigger className="text-muted-foreground hover:text-foreground" />
            <div className="h-5 w-px bg-border" />
            <div className="min-w-0">
              <h1 className="truncate text-sm font-semibold leading-none">{meta.title}</h1>
              <p className="mt-1 truncate font-mono text-[11px] text-muted-foreground">{meta.sub}</p>
            </div>
            <div className="ml-auto flex items-center gap-2">
              <div className="relative hidden md:block">
                <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-muted-foreground" />
                <input
                  placeholder="Search…  ⌘K"
                  className="h-8 w-64 rounded-md border border-border bg-secondary/60 pl-8 pr-3 font-mono text-xs text-foreground placeholder:text-muted-foreground focus:outline-none focus:ring-1 focus:ring-ring"
                />
              </div>
              <div className="flex items-center gap-2 rounded-md border border-border bg-secondary/60 px-2.5 py-1 font-mono text-[11px] text-muted-foreground">
                <span className="dot-pulse text-success" />
                <span className="text-foreground">operational</span>
              </div>
            </div>
          </header>

          <main className="flex-1 overflow-auto">
            <Outlet />
          </main>
        </div>
      </div>
    </SidebarProvider>
  );
}
