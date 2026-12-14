import "@testing-library/jest-dom/vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

const auth = vi.hoisted(() => ({ me: null as null | { email: string } }));
vi.mock("@/components/nav/AppShell", () => ({ useAuthContext: () => ({ me: auth.me, loading: false, refresh: () => {} }) }));

import { SessionLink, SignedOutOnly } from "./landing-client";

afterEach(cleanup);

describe("landing calls to action", () => {
  it("send a signed-out visitor to sign in", () => {
    auth.me = null;
    render(<><SessionLink>Sign in</SessionLink><SignedOutOnly>Continue with Google</SignedOutOnly></>);
    expect(screen.getByRole("link", { name: "Sign in" })).toHaveAttribute("href", "/login/sign-in");
    expect(screen.getByText("Continue with Google")).toBeInTheDocument();
  });

  it("offer a signed-in visitor the way back into the app instead", () => {
    auth.me = { email: "a@example.com" };
    render(<><SessionLink>Sign in</SessionLink><SignedOutOnly>Continue with Google</SignedOutOnly></>);
    expect(screen.getByRole("link", { name: "Open Crossread" })).toHaveAttribute("href", "/");
    expect(screen.queryByText("Continue with Google")).not.toBeInTheDocument();
  });
});
