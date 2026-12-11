// The source toggles: a question can leave a source out, but never all of them.

import "@testing-library/jest-dom/vitest";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { MessageInput } from "./MessageInput";

afterEach(cleanup);

describe("MessageInput source toggles", () => {
  it("turns a source off and keeps the sources' order", async () => {
    const onChoose = vi.fn();
    render(<MessageInput onSend={() => {}} disabled={false} sources={["jira", "notion", "gmail"]} chosen={["jira", "notion", "gmail"]} onChoose={onChoose} />);
    await userEvent.click(screen.getByRole("button", { name: "Notion" }));
    expect(onChoose).toHaveBeenCalledWith(["jira", "gmail"]);
  });

  it("will not turn off the last source left on", () => {
    render(<MessageInput onSend={() => {}} disabled={false} sources={["jira", "gmail"]} chosen={["gmail"]} onChoose={() => {}} />);
    expect(screen.getByRole("button", { name: "Gmail" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Jira" })).toHaveAttribute("aria-pressed", "false");
  });

  it("shows no toggles when there is only one source", () => {
    render(<MessageInput onSend={() => {}} disabled={false} sources={["jira"]} onChoose={() => {}} />);
    expect(screen.queryByRole("group", { name: "Sources to search" })).toBeNull();
  });
});
