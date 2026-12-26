import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Navigate, Route, Routes } from "react-router-dom";
import { BASE } from "@/lib/base";
import { Toaster as Sonner } from "@/components/ui/sonner";
import { Toaster } from "@/components/ui/toaster";
import { TooltipProvider } from "@/components/ui/tooltip";
import AdminLayout from "./components/admin/AdminLayout";
import { TokenGate } from "./components/admin/TokenGate";
import { extensionRoutes } from "@/lib/extensions";
import Overview from "./pages/Overview";
import Providers from "./pages/Providers";
import Credentials from "./pages/Credentials";
import Models from "./pages/Models";
import Routing from "./pages/Routing";
import Plans from "./pages/Plans";
import Users from "./pages/Users";
import UserDetail from "./pages/UserDetail";
import Usage from "./pages/Usage";
import SettingsPage from "./pages/Settings";
import AppDetail from "./pages/AppDetail";
import AppsList from "./pages/AppsList";
import SessionDetail from "./pages/SessionDetail";
import SessionsList from "./pages/SessionsList";
import RunDetail from "./pages/RunDetail";
import Experiments, { ExperimentDetail } from "./pages/Experiments";
import Alerts from "./pages/Alerts";
import Datasets, { DatasetDetail } from "./pages/Datasets";
import TracesList from "./pages/TracesList";
import TraceDetail from "./pages/TraceDetail";
import ApiKeys from "./pages/ApiKeys";
import Compare from "./pages/Compare";
import Audit from "./pages/Audit";
import NotFound from "./pages/NotFound.tsx";
import Setup from "./pages/Setup";
import { SetupGate } from "./components/admin/SetupGate";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (failureCount, err) => {
        // 4xx errors won't recover from a retry; only bounce on 5xx.
        const status = (err as { status?: number } | null)?.status;
        if (status && status >= 400 && status < 500) return false;
        return failureCount < 2;
      },
      refetchOnWindowFocus: false,
    },
  },
});

const App = () => (
  <QueryClientProvider client={queryClient}>
    <TooltipProvider>
      <Toaster />
      <Sonner />
      <TokenGate>
        <BrowserRouter
          basename={BASE || undefined}
          future={{
            // Opt in early to React Router v7 behaviour. Removes the
            // dev-console warnings and matches the v7 contract we'll
            // upgrade to. Both flags are pure migration switches.
            v7_startTransition: true,
            v7_relativeSplatPath: true,
          }}
        >
          <Routes>
            <Route path="/setup" element={<Setup />} />
            <Route element={<SetupGate><AdminLayout /></SetupGate>}>
              <Route path="/" element={<Overview />} />
              <Route path="/providers" element={<Providers />} />
              <Route path="/credentials" element={<Credentials />} />
              <Route path="/models" element={<Models />} />
              <Route path="/routing" element={<Routing />} />
              <Route path="/plans" element={<Plans />} />
              <Route path="/categories" element={<Navigate to="/credentials?tab=tiers" replace />} />
              <Route path="/users" element={<Users />} />
              <Route path="/users/:userId" element={<UserDetail />} />
              <Route path="/usage" element={<Usage />} />
              <Route path="/diagnostics" element={<Navigate to="/settings?tab=diagnostics" replace />} />
              <Route path="/settings" element={<SettingsPage />} />
              <Route path="/apps" element={<AppsList />} />
              <Route path="/apps/:appId" element={<AppDetail />} />
              <Route path="/sessions" element={<SessionsList />} />
              <Route path="/sessions/:sessionId" element={<SessionDetail />} />
              <Route path="/runs/:runId" element={<RunDetail />} />
              <Route path="/experiments" element={<Experiments />} />
              <Route path="/experiments/:name" element={<ExperimentDetail />} />
              <Route path="/traces" element={<TracesList />} />
              <Route path="/alerts" element={<Alerts />} />
              <Route path="/datasets" element={<Datasets />} />
              <Route path="/datasets/:id" element={<DatasetDetail />} />
              <Route path="/traces/:traceId" element={<TraceDetail />} />
              <Route path="/api-keys" element={<ApiKeys />} />
              <Route path="/pivot" element={<Navigate to="/usage?tab=pivot" replace />} />
              <Route path="/compare" element={<Compare />} />
              <Route path="/audit" element={<Audit />} />
              {extensionRoutes.map((r) => <Route key={r.path} path={r.path} element={r.element} />)}
            </Route>
            <Route path="*" element={<NotFound />} />
          </Routes>
        </BrowserRouter>
      </TokenGate>
    </TooltipProvider>
  </QueryClientProvider>
);

export default App;
