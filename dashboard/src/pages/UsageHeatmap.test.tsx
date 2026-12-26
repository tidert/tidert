import { describe, it, expect } from "vitest";
import { render, screen } from "@testing-library/react";
import { Heatmap } from "./Usage";

describe("Heatmap", () => {
  it("puts each cell at its own day and hour, Sunday included, when the gateway leaves the empty hours out", () => {
    render(
      <Heatmap
        cells={[
          { dow: 0, hour: 9, requests: 4, tokens: 100 },
          { dow: 1, hour: 14, requests: 7, tokens: 200 },
          { dow: 6, hour: 23, requests: 2, tokens: 50 },
        ]}
      />,
    );
    expect(screen.getByTitle(/^Sun 9:00 UTC · 4 requests/)).toBeInTheDocument();
    expect(screen.getByTitle(/^Mon 14:00 UTC · 7 requests/)).toBeInTheDocument();
    expect(screen.getByTitle(/^Sat 23:00 UTC · 2 requests/)).toBeInTheDocument();
    expect(screen.getByTitle(/^Mon 0:00 UTC · 0 requests/)).toBeInTheDocument();
    expect(screen.getAllByTitle(/UTC ·/)).toHaveLength(7 * 24);
  });
});
