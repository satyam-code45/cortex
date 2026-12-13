import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Header } from "@/components/nav/Header";
import type { Me } from "@/lib/types";

// Sources appears only once the server confirms an index, never provisionally.

vi.mock("next/navigation", () => ({
  usePathname: () => "/",
}));

vi.mock("@/lib/api", () => ({
  logout: vi.fn(),
}));

// no vitest globals, so testing-library cannot register its own cleanup
afterEach(cleanup);

const me: Me = {
  email: "someone@example.com",
  name: "Someone",
  avatar_url: "",
  has_llm_key: true,
};

function navLabels(): string[] {
  return screen
    .getAllByRole("link")
    .map((link) => link.textContent?.trim() ?? "")
    .filter(Boolean);
}

describe("Header navigation", () => {
  it("omits Sources while the capability is still unknown", () => {
    render(<Header me={me} />);
    expect(navLabels()).not.toContain("Sources");
  });

  it("omits Sources on a deployment with no index", () => {
    render(<Header me={me} indexingAvailable={false} />);
    expect(navLabels()).not.toContain("Sources");
  });

  it("shows Sources once the server reports an index", () => {
    render(<Header me={me} indexingAvailable />);
    expect(navLabels()).toContain("Sources");
  });

  it("always shows the entries that need no capability", () => {
    render(<Header me={me} indexingAvailable={false} />);
    const labels = navLabels();
    for (const label of ["Chat", "Actions", "Connections"]) {
      expect(labels).toContain(label);
    }
  });
});
