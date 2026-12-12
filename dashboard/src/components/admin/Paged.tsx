import { useState, type ReactNode } from "react";
import { Pager } from "@/components/admin/Pager";

export const ROWS_PER_PAGE = 20;

export function Paged<T>({ rows, size = ROWS_PER_PAGE, children }: { rows: readonly T[]; size?: number; children: (pageRows: T[]) => ReactNode }) {
  const [page, setPage] = useState(0);
  const pages = Math.max(1, Math.ceil(rows.length / size));
  const current = Math.min(page, pages - 1);
  const pageRows = rows.slice(current * size, (current + 1) * size);
  return (
    <>
      {children(pageRows)}
      {rows.length > size && (
        <Pager
          page={current + 1}
          label={`${pages} pages · ${rows.length} rows`}
          hasPrevious={current > 0}
          hasNext={current < pages - 1}
          onPrevious={() => setPage(current - 1)}
          onNext={() => setPage(current + 1)}
        />
      )}
    </>
  );
}
