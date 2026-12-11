import "@testing-library/jest-dom/vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";

import type { ConnectionsInfo } from "@/lib/types";

import { SetupPanel } from "./SetupPanel";

afterEach(cleanup);

const info = (over: Partial<ConnectionsInfo> = {}): ConnectionsInfo => ({
  mode: "user",
  use_demo_workspace: false,
  demo_available: true,
  indexing_available: false,
  one_click: { gmail: true, jira: true, notion: false },
  sources: {
    gmail: { status: "connected", identity: { email: "me@example.com" }, writes_enabled: false },
    jira: { status: "absent", writes_enabled: false },
    notion: { status: "error", writes_enabled: false },
  },
  ...over,
});

const row = (name: string) => screen.getByText(name).closest("li") as HTMLElement;

describe("SetupPanel", () => {
  it("says which tools are connected, and connects the rest in one click", () => {
    render(<SetupPanel needsKey={false} connections={info()} />);
    expect(within(row("Gmail")).getByText("Connected")).toBeInTheDocument();
    expect(within(row("Gmail")).getByText("me@example.com")).toBeInTheDocument();
    expect(within(row("Jira")).getByText("Not connected")).toBeInTheDocument();
    expect(within(row("Jira")).getByRole("link", { name: "Connect" }).getAttribute("href")).toMatch(/\/api\/connections\/jira\/connect$/);
    // No one-click app for Notion here: the token form is on Connections.
    expect(within(row("Notion")).getByText("Needs reconnecting")).toBeInTheDocument();
    expect(within(row("Notion")).getByRole("link", { name: "Reconnect" })).toHaveAttribute("href", "/connections");
    expect(screen.queryByText("Add your OpenAI key")).not.toBeInTheDocument();
  });

  it("puts the key first for a new account, and offers the demo", () => {
    const none = info({
      mode: "none",
      sources: {
        gmail: { status: "absent", writes_enabled: false },
        jira: { status: "absent", writes_enabled: false },
        notion: { status: "absent", writes_enabled: false },
      },
    });
    render(<SetupPanel needsKey connections={none} />);
    expect(screen.getByRole("link", { name: "Add key" })).toHaveAttribute("href", "/settings");
    expect(within(row("Gmail")).getByRole("link", { name: "Connect" }).getAttribute("href")).toMatch(/\/api\/connections\/gmail\/connect$/);
    expect(screen.getByRole("link", { name: "Try the demo workspace" })).toBeInTheDocument();
  });
});
