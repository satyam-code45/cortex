import { describe, expect, it } from "vitest";
import { passwordProblem } from "./set-password";

describe("passwordProblem", () => {
  it("matches the server's rules", () => {
    expect(passwordProblem("Ab1!")).toBe("use at least 8 characters");
    expect(passwordProblem("        ")).toBe("a password can't be only spaces");
    expect(passwordProblem("abcdef1!")).toBe("add an uppercase letter");
    expect(passwordProblem("ABCDEF1!")).toBe("add a lowercase letter");
    expect(passwordProblem("Abcdefg!")).toBe("add a number");
    expect(passwordProblem("Abcdef 1")).toBe("add a symbol, like ! or #");
    expect(passwordProblem("Abcdef1!")).toBeNull();
  });
});
