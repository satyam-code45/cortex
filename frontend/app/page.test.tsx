// Chat page onboarding: with no sources connected, point at Connections and
// refuse to send. API and SSE hook are mocked.

import "@testing-library/jest-dom/vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { ConnectionsInfo, Me } from "@/lib/types";
import Home from "./page";

const api = vi.hoisted(() => ({
  getConnections: vi.fn(),
  listConversations: vi.fn(),
  listMessages: vi.fn(),
  getTrace: vi.fn(),
  sendChat: vi.fn(),
}));
vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return {
    ...actual,
    getConnections: api.getConnections,
    listConversations: api.listConversations,
    listMessages: api.listMessages,
    getTrace: api.getTrace,
    sendChat: api.sendChat,
  };
});

// Has a key, so the missing-key prompt doesn't mask the sources one.
const authState = vi.hoisted(() => ({
  me: null as Me | null,
}));
vi.mock("@/components/nav/AppShell", () => ({
  useAuthContext: () => ({
    me: authState.me,
    loading: false,
    refresh: () => {},
  }),
}));

vi.mock("@/lib/useRunStream", () => ({
  useRunStream: () => ({
    events: [],
    answer: null,
    error: null,
    status: "terminal",
    waiting: [],
    reopen: () => {},
  }),
}));

const signedInUser: Me = {
  email: "new.user@example.com",
  name: "New User",
  avatar_url: "",
  has_llm_key: true,
};

// freshAccount has connected nothing and has not opted into any demo.
const freshAccount = (): ConnectionsInfo => ({
  mode: "none",
  demo_available: false,
  indexing_available: false,
  use_demo_workspace: false,
  sources: {
    jira: { status: "absent", writes_enabled: false },
    notion: { status: "absent", writes_enabled: false },
    gmail: { status: "absent", writes_enabled: false },
  },
});

const connectedAccount = (): ConnectionsInfo => ({
  ...freshAccount(),
  mode: "user",
  sources: {
    ...freshAccount().sources,
    jira: {
      status: "connected",
      writes_enabled: false,
      identity: { site_url: "https://own.atlassian.net", account_name: "New User" },
      updated_at: "2026-09-01T10:00:00Z",
    },
  },
});

beforeEach(() => {
  authState.me = signedInUser;
  api.getConnections.mockReset();
  api.listConversations.mockReset().mockResolvedValue([]);
  api.listMessages.mockReset().mockResolvedValue([]);
  api.getTrace.mockReset();
  api.sendChat.mockReset();
});

afterEach(() => {
  cleanup();
});

describe("Home onboarding with no connected sources", () => {
  // An in-place empty state with a link, not a redirect.
  it("offers a user with zero connections a way to Connections and will not let them ask", async () => {
    api.getConnections.mockResolvedValue(freshAccount());
    render(<Home />);

    // The setup panel lists each tool with its own Connect button.
    expect(await screen.findAllByText("Not connected")).toHaveLength(3);
    expect(screen.getAllByRole("link", { name: "Connect" })).toHaveLength(3);
    expect(screen.getByRole("link", { name: "Manage" })).toHaveAttribute("href", "/connections");

    // A question that can't run must not be sendable.
    expect(screen.getByRole("textbox")).toBeDisabled();
  });

  it("says nothing about connecting once the user has a source", async () => {
    api.getConnections.mockResolvedValue(connectedAccount());
    render(<Home />);

    await waitFor(() => expect(api.getConnections).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByRole("textbox")).toBeEnabled());
    expect(
      screen.queryByText(/Connect a source to start asking questions/i),
    ).toBeNull();
  });

  it("does not disable the input when the connections lookup fails", async () => {
    // A failed probe must not lock the input; the server decides.
    api.getConnections.mockRejectedValue(new Error("network down"));
    render(<Home />);

    await waitFor(() => expect(api.getConnections).toHaveBeenCalled());
    await waitFor(() => expect(screen.getByRole("textbox")).toBeEnabled());
    expect(
      screen.queryByText(/Connect a source to start asking questions/i),
    ).toBeNull();
  });
});

describe("Home trace on reopening a conversation", () => {
  it("shows the latest answer's trace without clicking Show trace", async () => {
    // jsdom has no layout, so no scrollIntoView; the thread calls it on load.
    Element.prototype.scrollIntoView ??= () => {};
    authState.me = signedInUser;
    api.getConnections.mockResolvedValue(connectedAccount());
    const at = "2026-12-11T10:00:00Z";
    api.listConversations.mockResolvedValue([{ id: "c1", title: "my last emails", created_at: at, updated_at: at }]);
    api.listMessages.mockResolvedValue([
      { id: "m1", role: "user", content: "first", agent_run_id: null, created_at: at },
      { id: "m2", role: "assistant", content: "older answer", agent_run_id: "run-old", created_at: at },
      { id: "m3", role: "user", content: "second", agent_run_id: null, created_at: at },
      { id: "m4", role: "assistant", content: "newest answer", agent_run_id: "run-new", created_at: at },
    ]);
    api.getTrace.mockReturnValue(new Promise(() => {}));
    render(<Home />);

    (await screen.findAllByText("my last emails"))[0].click();

    await waitFor(() => expect(api.getTrace).toHaveBeenCalledWith("run-new"));
  });

  it("reattaches to a question still being worked on instead of looking stopped", async () => {
    Element.prototype.scrollIntoView ??= () => {};
    authState.me = signedInUser;
    api.getConnections.mockResolvedValue(connectedAccount());
    const at = "2026-12-11T10:00:00Z";
    api.listConversations.mockResolvedValue([
      { id: "c1", title: "still running", created_at: at, updated_at: at, active_run_id: "run-live" },
    ]);
    api.listMessages.mockResolvedValue([
      { id: "m1", role: "user", content: "summarize my last 5 emails", agent_run_id: null, created_at: at },
    ]);
    render(<Home />);

    (await screen.findAllByText("still running"))[0].click();

    // Reattached: input is held until the run answers.
    await waitFor(() => expect(screen.getByRole("textbox")).toBeDisabled());
  });
});
