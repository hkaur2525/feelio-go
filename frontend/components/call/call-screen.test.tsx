import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/lib/api";
import type { FamilyMember } from "@/lib/family";
import type { User } from "@/lib/types";

const apiMock = vi.fn();
const setUser = vi.fn();
let currentUser: User;

vi.mock("next/navigation", () => ({ useRouter: () => ({ push: vi.fn(), replace: vi.fn() }) }));
vi.mock("@/lib/api", async (orig) => ({ ...(await orig<typeof import("@/lib/api")>()), api: (...a: unknown[]) => apiMock(...a) }));
vi.mock("@/lib/call/mic", async (orig) => ({
  ...(await orig<typeof import("@/lib/call/mic")>()),
  getMicStream: vi.fn(async () => ({ getAudioTracks: () => [], getTracks: () => [] })),
  openMic: vi.fn(async () => ({ stop() {} })),
}));
vi.mock("@/lib/auth", () => ({ useAuth: () => ({ user: currentUser, setUser }) }));

// The 3D avatar needs WebGL; replace it with a stub that reports ready.
vi.mock("@/components/call/avatar-stage", async () => {
  const React = await import("react");
  return {
    AvatarStage: React.forwardRef(function Stub({ onStatus }: { onStatus?: (s: string) => void }, ref) {
      React.useImperativeHandle(ref, () => ({ play() {}, playStream() {}, stopStream() {}, interrupt() {}, unlock: async () => {} }));
      React.useEffect(() => onStatus?.("ready"), [onStatus]);
      return <div data-testid="avatar" />;
    }),
  };
});

import { avatarFor, CallScreen } from "@/components/call/call-screen";

const member: FamilyMember = {
  id: "11111111-1111-1111-1111-111111111111", name: "Mia", date_of_birth: "2016-04-12", age: 10,
  profile: {}, interests: {}, psychological_profile: {}, social_needs: {}, created_at: "", updated_at: "",
};
const baseUser: User = { id: "u", email: "p@example.com", name: "Pat", phone: null, country: null, address: null, call_consent_at: null, created_at: "" };

beforeEach(() => {
  apiMock.mockReset();
  setUser.mockReset();
  currentUser = baseUser;
});

describe("CallScreen", () => {
  it("asks for consent first, and only enables Continue after agreeing", async () => {
    const user = userEvent.setup();
    apiMock.mockResolvedValue({ ...baseUser, call_consent_at: "2026-01-01T00:00:00Z" });
    render(<CallScreen member={member} />);

    expect(screen.getByText(/AI. It is not a person, doctor or licensed therapist/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /start call/i })).not.toBeInTheDocument();
    const cont = screen.getByRole("button", { name: "Continue" });
    expect(cont).toBeDisabled();

    await user.click(screen.getByRole("checkbox"));
    expect(cont).toBeEnabled();
    await user.click(cont);

    await waitFor(() => expect(apiMock).toHaveBeenCalledWith("/me/consent", { method: "POST" }));
    expect(setUser).toHaveBeenCalledWith(expect.objectContaining({ call_consent_at: "2026-01-01T00:00:00Z" }));
  });

  it("offers Start call once consent exists and the avatar is ready", async () => {
    currentUser = { ...baseUser, call_consent_at: "2026-01-01T00:00:00Z" };
    render(<CallScreen member={member} />);
    expect(screen.getByRole("heading", { name: "Talk with Feelio" })).toBeInTheDocument();
    expect(await screen.findByRole("button", { name: "Start call" })).toBeEnabled();
    expect(screen.queryByText(/Before the first call/)).not.toBeInTheDocument();
  });

  it("gives each family member a stable avatar", () => {
    expect(avatarFor(member.id)).toEqual(avatarFor(member.id));
    const urls = new Set(["a", "b", "c", "d", "e", "f", "g", "h"].map((id) => avatarFor(id).url));
    expect(urls.size).toBeGreaterThan(1);
  });

  describe("live provider", () => {
    const consented = () => {
      currentUser = { ...baseUser, call_consent_at: "2026-01-01T00:00:00Z" };
      // Both start endpoints fail the same way; only which one is called matters here.
      apiMock.mockRejectedValue(new ApiError(403, "consent_required", "Please accept the notice."));
    };
    const startedPaths = () => apiMock.mock.calls.map((c) => c[0]);

    it("starts a Gemini call through the ticket endpoint by default", async () => {
      consented();
      const user = userEvent.setup();
      render(<CallScreen member={member} />);
      await user.click(await screen.findByRole("button", { name: "Start call" }));
      await waitFor(() => expect(startedPaths()).toContain("/calls/"));
      expect(startedPaths()).not.toContain("/calls/realtime");
    });

    it.each(["openai", "azure_openai"] as const)("starts a %s call through the realtime endpoint", async (provider) => {
      consented();
      const user = userEvent.setup();
      render(<CallScreen member={member} provider={provider} />);
      await user.click(await screen.findByRole("button", { name: "Start call" }));
      await waitFor(() => expect(startedPaths()).toContain("/calls/realtime"));
      expect(startedPaths()).not.toContain("/calls/");
      expect(apiMock).toHaveBeenCalledWith("/calls/realtime", { method: "POST", body: { member_id: member.id } });
      // The server refusing the call (here: consent) shows its message on the intro screen.
      expect(await screen.findByText("Please accept the notice before starting a call.")).toBeInTheDocument();
    });
  });
});
