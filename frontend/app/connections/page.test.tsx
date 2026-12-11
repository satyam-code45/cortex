// The connections page states: demo mode with
// nothing connected, connected cards showing identity, an errored connection
// offering reconnect, the demo-workspace toggle, and paste-form validation
// errors surfacing inline (the 422 carries the provider's own reason).
//
// The API module is mocked (the network contract is tested in Go);
// ApiRequestError stays real so the page's instanceof checks run.

import "@testing-library/jest-dom/vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ApiRequestError } from "@/lib/api";
import type { ConnectionsInfo } from "@/lib/types";
import ConnectionsPage from "./page";

const searchParams = vi.hoisted(() => ({ value: "" }));
vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(searchParams.value),
}));

const api = vi.hoisted(() => ({
  getConnections: vi.fn(),
  putJiraConnection: vi.fn(),
  putNotionConnection: vi.fn(),
  deleteConnection: vi.fn(),
  putConnectionsMode: vi.fn(),
  gmailConnectUrl: vi.fn(() => "http://localhost:8080/api/connections/gmail/connect"),
}));
vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return {
    ...actual,
    getConnections: api.getConnections,
    putJiraConnection: api.putJiraConnection,
    putNotionConnection: api.putNotionConnection,
    deleteConnection: api.deleteConnection,
    putConnectionsMode: api.putConnectionsMode,
    gmailConnectUrl: api.gmailConnectUrl,
  };
});

// demoInfo is a fresh user on a deployment that offers a demo workspace:
// nothing connected, so nothing is searched until they connect a source or opt
// into the demo.
const demoInfo = (): ConnectionsInfo => ({
  mode: "none",
  demo_available: true,
  indexing_available: true,
  use_demo_workspace: false,
  sources: {
    jira: { status: "absent", writes_enabled: false },
    notion: { status: "absent", writes_enabled: false },
    gmail: { status: "absent", writes_enabled: false },
  },
});

// jiraConnectedInfo is a user who pasted a working Jira token.
const jiraConnectedInfo = (): ConnectionsInfo => ({
  mode: "user",
  demo_available: true,
  indexing_available: true,
  use_demo_workspace: false,
  sources: {
    jira: {
      status: "connected",
      writes_enabled: false,
      identity: {
        site_url: "https://satyam.atlassian.net",
        account_name: "Satyam Jha",
      },
      updated_at: "2026-08-30T10:00:00Z",
    },
    notion: { status: "absent", writes_enabled: false },
    gmail: { status: "absent", writes_enabled: false },
  },
});

// gmailErroredInfo is a user whose Gmail refresh token was revoked.
// gmailConnectedInfo is a user who just finished the Gmail OAuth callback.
const gmailConnectedInfo = (): ConnectionsInfo => ({
  mode: "user",
  demo_available: true,
  indexing_available: true,
  use_demo_workspace: false,
  sources: {
    jira: { status: "absent", writes_enabled: false },
    notion: { status: "absent", writes_enabled: false },
    gmail: {
      status: "connected",
      writes_enabled: false,
      identity: { email: "satyam@gmail.example" },
      updated_at: "2026-08-30T10:00:00Z",
    },
  },
});

const gmailErroredInfo = (): ConnectionsInfo => ({
  mode: "user",
  demo_available: true,
  indexing_available: true,
  use_demo_workspace: false,
  sources: {
    jira: { status: "absent", writes_enabled: false },
    notion: { status: "absent", writes_enabled: false },
    gmail: {
      status: "error",
      writes_enabled: false,
      identity: { email: "satyam@gmail.example" },
      last_error: "oauth invalid_grant: Token has been expired or revoked.",
      updated_at: "2026-08-30T10:00:00Z",
    },
  },
});

beforeEach(() => {
  api.getConnections.mockReset();
  api.putJiraConnection.mockReset();
  api.putNotionConnection.mockReset();
  api.deleteConnection.mockReset();
  api.putConnectionsMode.mockReset();
  searchParams.value = "";
});

afterEach(() => {
  cleanup();
});

describe("ConnectionsPage states", () => {
  it("shows a loading state until the overview answers", () => {
    api.getConnections.mockReturnValue(new Promise(() => {})); // never settles
    render(<ConnectionsPage />);
    expect(screen.getByText("Loading…")).toBeInTheDocument();
  });

  it("tells a fresh user nothing is connected, and offers the demo where one exists", async () => {
    api.getConnections.mockResolvedValue(demoInfo());
    render(<ConnectionsPage />);

    // A fresh account searches nothing until it connects a source. It used to
    // land in demo mode, which quietly made the deployment owner's real Jira
    // and mailbox the default identity of every new account.
    expect(
      await screen.findByText(/No sources connected yet/),
    ).toBeInTheDocument();
    // The demo is offered, not inherited — and only because this fixture's
    // deployment has one.
    expect(screen.getByLabelText(/Use demo workspace/)).toBeInTheDocument();
    // The three cards.
    expect(screen.getByRole("heading", { name: "Jira" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Notion" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Gmail" })).toBeInTheDocument();
    // Gmail offers the first-time connect, not a reconnect.
    expect(
      screen.getByRole("button", { name: "Connect Gmail" }),
    ).toBeInTheDocument();
    // The help link points at Atlassian's token page.
    expect(screen.getByRole("link", { name: /id.atlassian.com/ })).toHaveAttribute(
      "href",
      expect.stringContaining("id.atlassian.com"),
    );
  });

  it("renders a connected Jira card with its identity and a disconnect", async () => {
    api.getConnections.mockResolvedValue(jiraConnectedInfo());
    render(<ConnectionsPage />);

    expect(await screen.findByText("Connected")).toBeInTheDocument();
    expect(
      screen.getByText(/https:\/\/satyam\.atlassian\.net · Satyam Jha/),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/your connected sources/),
    ).toBeInTheDocument();
    // With a connection, the demo toggle appears, unchecked.
    expect(screen.getByLabelText(/Use demo workspace/)).not.toBeChecked();

    api.deleteConnection.mockResolvedValue(undefined);
    api.getConnections.mockResolvedValue(demoInfo());
    const user = userEvent.setup();
    await user.click(screen.getByRole("button", { name: "Disconnect" }));

    await waitFor(() =>
      expect(api.deleteConnection).toHaveBeenCalledWith("jira"),
    );
    // Disconnecting the last source returns the account to having nothing
    // connected — not to the demo workspace, which is now only ever entered on
    // purpose.
    expect(
      await screen.findByText(/No sources connected yet/),
    ).toBeInTheDocument();
  });

  it("renders an errored Gmail connection as needs-reconnecting with the reason and a Reconnect button", async () => {
    api.getConnections.mockResolvedValue(gmailErroredInfo());
    render(<ConnectionsPage />);

    expect(await screen.findByText("Needs reconnecting")).toBeInTheDocument();
    expect(
      screen.getByText(/Token has been expired or revoked/),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Reconnect Gmail" }),
    ).toBeInTheDocument();
    // An errored connection still counts as a connection: the page stays in
    // user mode, never a silent demo swap.
    expect(screen.getByText(/your connected sources/)).toBeInTheDocument();
  });

  // A deployment with no demo workspace must not advertise a mode it
  // cannot enter. The card is the only way in, so its absence is the control.
  it("offers no demo card when the deployment has no demo workspace", async () => {
    api.getConnections.mockResolvedValue({
      ...demoInfo(),
      demo_available: false,
      indexing_available: false,
    });
    render(<ConnectionsPage />);

    expect(
      await screen.findByText(/No sources connected yet/),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText(/Use demo workspace/)).toBeNull();
    // ...and the copy does not dangle a demo that does not exist.
    expect(screen.queryByText(/try the demo workspace/i)).toBeNull();
    // The three connect cards are still the whole point of the page.
    expect(screen.getByRole("heading", { name: "Jira" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Notion" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Gmail" })).toBeInTheDocument();
  });

  // The same user on a deployment that DOES have one is offered it, and told
  // whose data it is: read-only, and the project owner's.
  it("offers the demo card, named and read-only, when the deployment has one", async () => {
    api.getConnections.mockResolvedValue({
      ...demoInfo(),
      demo_available: true,
      indexing_available: true,
      demo_sources: ["jira", "notion"],
    });
    render(<ConnectionsPage />);

    expect(
      await screen.findByLabelText(/Use demo workspace/),
    ).not.toBeChecked();
    // The card says plainly what the demo is: read-only, and only the sources
    // the deployment actually offers.
    expect(screen.getByText(/read-only: jira, notion/)).toBeInTheDocument();
  });

  // A user who connected a source on a demo-less deployment is not offered the
  // toggle either: the card is gated on the deployment, not on the user.
  it("offers no demo card to a connected user when there is no demo workspace", async () => {
    api.getConnections.mockResolvedValue({
      ...jiraConnectedInfo(),
      demo_available: false,
      indexing_available: false,
    });
    render(<ConnectionsPage />);

    expect(await screen.findByText("Connected")).toBeInTheDocument();
    expect(screen.queryByLabelText(/Use demo workspace/)).toBeNull();
  });

  it("flips the demo toggle through the API and renders the returned overview", async () => {
    api.getConnections.mockResolvedValue(jiraConnectedInfo());
    api.putConnectionsMode.mockResolvedValue({
      ...jiraConnectedInfo(),
      mode: "demo",
      use_demo_workspace: true,
    });
    const user = userEvent.setup();
    render(<ConnectionsPage />);

    await user.click(await screen.findByLabelText(/Use demo workspace/));

    await waitFor(() =>
      expect(api.putConnectionsMode).toHaveBeenCalledWith(true),
    );
    expect(await screen.findByText(/the demo toggle is on/)).toBeInTheDocument();
    expect(screen.getByLabelText(/Use demo workspace/)).toBeChecked();
  });
});

describe("ConnectionsPage paste forms", () => {
  it("keeps the Jira submit disabled until all three fields are filled", async () => {
    api.getConnections.mockResolvedValue(demoInfo());
    const user = userEvent.setup();
    render(<ConnectionsPage />);
    await screen.findByRole("heading", { name: "Jira" });

    // Both paste forms submit with the same label; the Jira card renders first.
    const submit = screen.getAllByRole("button", {
      name: "Validate & connect",
    })[0];
    expect(submit).toBeDisabled();

    await user.type(screen.getByLabelText("Site URL"), "https://satyam.atlassian.net");
    await user.type(screen.getByLabelText("Email"), "satyam@example.com");
    expect(submit).toBeDisabled(); // token still missing
    await user.type(screen.getByLabelText("API token"), "jira-token");
    expect(submit).toBeEnabled();
  });

  it("submits the Jira form and shows a 422's provider reason inline", async () => {
    api.getConnections.mockResolvedValue(demoInfo());
    api.putJiraConnection.mockRejectedValue(
      new ApiRequestError(
        422,
        "Basic auth with password is not allowed on this instance.",
      ),
    );
    const user = userEvent.setup();
    render(<ConnectionsPage />);
    await screen.findByRole("heading", { name: "Jira" });

    await user.type(screen.getByLabelText("Site URL"), "https://satyam.atlassian.net");
    await user.type(screen.getByLabelText("Email"), "satyam@example.com");
    await user.type(screen.getByLabelText("API token"), "sk-bad");
    await user.click(
      screen.getAllByRole("button", { name: "Validate & connect" })[0],
    );

    await waitFor(() =>
      expect(api.putJiraConnection).toHaveBeenCalledWith(
        "https://satyam.atlassian.net",
        "satyam@example.com",
        "sk-bad",
      ),
    );
    // Atlassian's own words, inline in the card.
    expect(
      await screen.findByText(
        "Basic auth with password is not allowed on this instance.",
      ),
    ).toBeInTheDocument();
    // Nothing pretends to be connected.
    expect(screen.queryByText("Connected")).toBeNull();
  });

  it("connects Jira on success, clears the token field, and reloads the overview", async () => {
    api.getConnections.mockResolvedValueOnce(demoInfo());
    api.putJiraConnection.mockResolvedValue({
      status: "connected",
      writes_enabled: false,
      identity: {
        site_url: "https://satyam.atlassian.net",
        account_name: "Satyam Jha",
      },
    });
    api.getConnections.mockResolvedValueOnce(jiraConnectedInfo());
    const user = userEvent.setup();
    render(<ConnectionsPage />);
    await screen.findByRole("heading", { name: "Jira" });

    await user.type(screen.getByLabelText("Site URL"), "https://satyam.atlassian.net");
    await user.type(screen.getByLabelText("Email"), "satyam@example.com");
    await user.type(screen.getByLabelText("API token"), "jira-token-42");
    await user.click(
      screen.getAllByRole("button", { name: "Validate & connect" })[0],
    );

    expect(await screen.findByText("Connected")).toBeInTheDocument();
    expect(
      screen.getByText(/https:\/\/satyam\.atlassian\.net · Satyam Jha/),
    ).toBeInTheDocument();
    // The pasted credential does not linger in the form.
    expect(screen.getByLabelText("API token")).toHaveValue("");
  });

  it("shows a Notion 422's provider reason inline", async () => {
    api.getConnections.mockResolvedValue(demoInfo());
    api.putNotionConnection.mockRejectedValue(
      new ApiRequestError(422, "API token is invalid."),
    );
    const user = userEvent.setup();
    render(<ConnectionsPage />);
    await screen.findByRole("heading", { name: "Notion" });

    const notionSubmit = screen
      .getAllByRole("button", { name: "Validate & connect" })
      .at(-1)!;
    expect(notionSubmit).toBeDisabled();
    await user.type(screen.getByLabelText("Integration token"), "ntn_bad");
    expect(notionSubmit).toBeEnabled();
    await user.click(notionSubmit);

    await waitFor(() =>
      expect(api.putNotionConnection).toHaveBeenCalledWith("ntn_bad"),
    );
    expect(await screen.findByText("API token is invalid.")).toBeInTheDocument();
  });
});

describe("ConnectionsPage Gmail callback banner", () => {
  it("shows the success banner after ?connected=gmail", async () => {
    searchParams.value = "connected=gmail";
    // After a successful callback the API reports gmail connected — the
    // banner is gated on that live state, so a disconnect on the same page
    // cannot leave a stale "connected" banner contradicting the card.
    api.getConnections.mockResolvedValue(gmailConnectedInfo());
    render(<ConnectionsPage />);
    expect(await screen.findByText("Gmail connected.")).toBeInTheDocument();
  });

  it("suppresses the success banner when gmail is no longer connected", async () => {
    searchParams.value = "connected=gmail";
    api.getConnections.mockResolvedValue(demoInfo());
    render(<ConnectionsPage />);
    await screen.findByText("Connect Gmail");
    expect(screen.queryByText("Gmail connected.")).not.toBeInTheDocument();
  });

  it("explains a declined consent after ?error=access_denied", async () => {
    searchParams.value = "error=access_denied";
    api.getConnections.mockResolvedValue(demoInfo());
    render(<ConnectionsPage />);
    expect(
      await screen.findByText(/Google access was declined/),
    ).toBeInTheDocument();
  });
});

// oneClickInfo is a fresh user on a deployment with the Atlassian and Notion
// OAuth apps configured.
const oneClickInfo = (): ConnectionsInfo => ({
  ...demoInfo(),
  one_click: { jira: true, notion: true, gmail: true },
});

describe("ConnectionsPage one-click Jira and Notion", () => {
  it("leads with Connect buttons and tucks the token forms away", async () => {
    searchParams.value = "";
    api.getConnections.mockResolvedValue(oneClickInfo());
    render(<ConnectionsPage />);

    const jira = await screen.findByRole("button", { name: "Connect Jira" });
    const notion = screen.getByRole("button", { name: "Connect Notion" });
    expect(jira).toBeInTheDocument();
    expect(notion).toBeInTheDocument();
    // The paste forms are still there for anyone who wants them, but folded:
    // the fields are not visible until the disclosure is opened.
    expect(screen.getByText("Use an API token instead")).toBeInTheDocument();
    expect(screen.getByText("Use an integration token instead")).toBeInTheDocument();
    expect(screen.getByPlaceholderText("https://your-site.atlassian.net")).not.toBeVisible();
  });

  it("keeps the paste forms up front when the deployment has no OAuth apps", async () => {
    searchParams.value = "";
    api.getConnections.mockResolvedValue(demoInfo());
    render(<ConnectionsPage />);
    await screen.findByText("Connect Gmail");
    expect(screen.queryByRole("button", { name: "Connect Jira" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Connect Notion" })).not.toBeInTheDocument();
    expect(screen.getByPlaceholderText("https://your-site.atlassian.net")).toBeVisible();
  });

  it("shows the Jira success banner after ?connected=jira", async () => {
    searchParams.value = "connected=jira";
    api.getConnections.mockResolvedValue({ ...jiraConnectedInfo(), one_click: { jira: true } });
    render(<ConnectionsPage />);
    expect(await screen.findByText("Jira connected.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reconnect Jira" })).toBeInTheDocument();
  });

  it("names the tool when a consent is declined", async () => {
    searchParams.value = "error=access_denied&source=notion";
    api.getConnections.mockResolvedValue(oneClickInfo());
    render(<ConnectionsPage />);
    expect(await screen.findByText(/Notion access was declined/)).toBeInTheDocument();
  });

  it("explains a consent that granted no Jira site", async () => {
    searchParams.value = "error=jira_no_site&source=jira";
    api.getConnections.mockResolvedValue(oneClickInfo());
    render(<ConnectionsPage />);
    expect(await screen.findByText(/pick your Jira site/)).toBeInTheDocument();
  });
});
