import { Repeat } from "lucide-react";
import type { DashboardExtension } from "@/lib/extensions";
import Replays, { ReplayDetail } from "./pages/Replays";
import { ReplayDatasetAction } from "./pages/ReplayDatasetAction";

const enterprise: DashboardExtension = {
  routes: [
    { path: "/replays", element: <Replays /> },
    { path: "/replays/:id", element: <ReplayDetail /> },
  ],
  nav: [{ section: "Analyze", after: "Datasets", title: "Replays", url: "/replays", icon: Repeat }],
  datasetActions: [ReplayDatasetAction],
};

export default enterprise;
