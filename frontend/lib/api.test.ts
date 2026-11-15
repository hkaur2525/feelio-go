import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { api, ApiError, getToken, setToken, UNAUTHORIZED_EVENT } from "@/lib/api";

function mockFetch(status: number, body?: unknown) {
  const fn = vi.fn().mockResolvedValue(
    new Response(body === undefined ? null : JSON.stringify(body), { status }),
  );
  vi.stubGlobal("fetch", fn);
  return fn;
}

describe("api client", () => {
  beforeEach(() => window.localStorage.clear());
  afterEach(() => vi.unstubAllGlobals());

  it("sends the Bearer token and parses JSON", async () => {
    setToken("abc");
    const fetchFn = mockFetch(200, { hello: "world" });
    await expect(api("/me")).resolves.toEqual({ hello: "world" });
    const init = fetchFn.mock.calls[0][1] as RequestInit;
    expect((init.headers as Record<string, string>).Authorization).toBe("Bearer abc");
  });

  it("maps validation errors to ApiError with fields", async () => {
    mockFetch(422, { error: { code: "validation_failed", message: "bad", fields: { email: "Enter a valid email." } } });
    const err = (await api("/auth/signup", { method: "POST", body: {}, auth: false }).catch((e) => e)) as ApiError;
    expect(err).toBeInstanceOf(ApiError);
    expect(err.status).toBe(422);
    expect(err.fields).toEqual({ email: "Enter a valid email." });
  });

  it("clears the token and signals on 401", async () => {
    setToken("stale");
    mockFetch(401, { error: { code: "unauthorized", message: "expired" } });
    const handler = vi.fn();
    window.addEventListener(UNAUTHORIZED_EVENT, handler);
    await expect(api("/me")).rejects.toBeInstanceOf(ApiError);
    window.removeEventListener(UNAUTHORIZED_EVENT, handler);
    expect(getToken()).toBeNull();
    expect(handler).toHaveBeenCalledTimes(1);
  });

  it("returns undefined for 204", async () => {
    mockFetch(204);
    await expect(api("/auth/logout", { method: "POST" })).resolves.toBeUndefined();
  });

  it("reports network failures", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("failed")));
    await expect(api("/me")).rejects.toMatchObject({ code: "network_error" });
  });
});
