import type { ComponentType, ReactNode } from "react";
import type { LucideIcon } from "lucide-react";

/** A page an extension adds to the dashboard. */
export interface ExtensionRoute {
  path: string;
  element: ReactNode;
}

/** A sidebar entry an extension adds, placed right after an existing entry of a section. */
export interface ExtensionNavItem {
  section: string;
  after: string;
  title: string;
  url: string;
  icon: LucideIcon;
}

/** An action an extension adds to a dataset's header. */
export type DatasetAction = ComponentType<{ dataset: number; name: string; disabled: boolean }>;

/** What an optional part of the dashboard adds to it. */
export interface DashboardExtension {
  routes?: ExtensionRoute[];
  nav?: ExtensionNavItem[];
  datasetActions?: DatasetAction[];
}

const loaded = import.meta.glob<{ default: DashboardExtension }>("../ee/index.tsx", { eager: true });

/** The extensions present in this build; empty when src/ee is absent. */
export const extensions: DashboardExtension[] = Object.values(loaded).map((m) => m.default);

export const extensionRoutes: ExtensionRoute[] = extensions.flatMap((e) => e.routes ?? []);
export const extensionNav: ExtensionNavItem[] = extensions.flatMap((e) => e.nav ?? []);
export const datasetActions: DatasetAction[] = extensions.flatMap((e) => e.datasetActions ?? []);
