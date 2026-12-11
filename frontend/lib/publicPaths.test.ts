import { describe, expect, it } from "vitest";

import { isPublicPath } from "./publicPaths";

describe("isPublicPath", () => {
  it("lets signed-out visitors stay on the landing, guide and legal pages", () => {
    for (const p of ["/login", "/login/sign-in", "/guide", "/privacy", "/terms"]) {
      expect(isPublicPath(p)).toBe(true);
    }
  });

  it("keeps everything else behind sign-in, including look-alike paths", () => {
    for (const p of ["/", "/connections", "/settings", "/actions", "/privacy-export", "/termsheet", "/guides"]) {
      expect(isPublicPath(p)).toBe(false);
    }
  });
});
