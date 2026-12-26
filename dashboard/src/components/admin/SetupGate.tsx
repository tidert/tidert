import { Navigate } from "react-router-dom";
import { useSetupState } from "@/lib/api/setup";

export function SetupGate({ children }: { children: React.ReactNode }) {
  const setup = useSetupState();
  if (setup.isLoading) return null;
  if (setup.data && !setup.data.finished) return <Navigate to="/setup" replace />;
  return <>{children}</>;
}
