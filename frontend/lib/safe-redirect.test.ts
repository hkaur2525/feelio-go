import { describe, expect, it } from "vitest";

import { safeNext } from "@/lib/safe-redirect";

describe("safeNext", () => {
  it("allows in-app paths including query strings", () => {
    expect(safeNext("/dashboard/talk/?memberId=1")).toBe("/dashboard/talk/?memberId=1");
  });
  it("rejects external and protocol-relative URLs", () => {
    for (const bad of ["https://evil.com", "//evil.com", "/\\evil.com", "javascript:alert(1)", ""]) {
      expect(safeNext(bad)).toBe("/dashboard/");
    }
  });
  it("falls back when missing", () => {
    expect(safeNext(null)).toBe("/dashboard/");
    expect(safeNext(undefined, "/x/")).toBe("/x/");
  });
});
