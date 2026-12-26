import { afterEach, describe, expect, it } from "vitest";
import { storedTheme, saveTheme } from "./theme";

describe("theme", () => {
  afterEach(() => localStorage.clear());

  it("is dark until someone picks light", () => {
    expect(storedTheme()).toBe("dark");
    localStorage.setItem("dashboard_theme", "something else");
    expect(storedTheme()).toBe("dark");
  });

  it("keeps the theme someone picked", () => {
    saveTheme("light");
    expect(storedTheme()).toBe("light");
    expect(document.documentElement.classList.contains("dark")).toBe(false);
    saveTheme("dark");
    expect(storedTheme()).toBe("dark");
    expect(document.documentElement.classList.contains("dark")).toBe(true);
  });
});
