import { createContext, useContext } from 'react';

export type HeaderSlots = { section?: string; crumb: HTMLElement | null; actions: HTMLElement | null };

export const HeaderSlotsContext = createContext<HeaderSlots | null>(null);

export function useHeaderSlots() {
  return useContext(HeaderSlotsContext);
}
