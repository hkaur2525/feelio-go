import { describe, expect, it } from "vitest";

import { buildPayload, emptyFormValues, stepForErrorKey, toFormValues, type FamilyMember } from "@/lib/family";
import { questions } from "@/lib/profile-questions";

describe("profile-questions.json", () => {
  it("has unique keys per store/group and complete scale labels", () => {
    const seen = new Set<string>();
    for (const s of questions.sections) {
      for (const f of s.fields) {
        const id = `${s.store}.${s.group ?? ""}.${f.key}`;
        expect(seen.has(id), `duplicate ${id}`).toBe(false);
        seen.add(id);
        if (f.type === "scale") {
          expect(f.low && f.high, `${id} needs low/high`).toBeTruthy();
        }
        if (f.type === "select") expect(f.options?.length).toBeGreaterThan(0);
      }
    }
  });
});

describe("buildPayload", () => {
  it("drops empty answers, trims text and nests grouped sections", () => {
    const v = emptyFormValues();
    v.name = "  Mia ";
    v.date_of_birth = "2016-04-12";
    v.profile = { relationship: "Child", is_student: true, grade: " 4th ", notes: "" };
    v.interests = { hobbies: ["Lego"], favorite_food: "" };
    v.psychological_profile.temperament = { anger_frequency: 4, worry: undefined };
    v.social_needs = { belonging: 5 };

    const p = buildPayload(v);
    expect(p.name).toBe("Mia");
    expect(p.profile).toEqual({ relationship: "Child", is_student: true, grade: "4th" });
    expect(p.interests).toEqual({ hobbies: ["Lego"] });
    expect(p.psychological_profile).toEqual({ temperament: { anger_frequency: 4 } });
    expect(p.social_needs).toEqual({ belonging: 5 });
  });

  it("omits the grade when the person is not a student", () => {
    const v = emptyFormValues();
    v.profile = { is_student: false, grade: "4th" };
    expect(buildPayload(v).profile).toEqual({ is_student: false });
  });

  it("ignores keys that aren't in the shared question config", () => {
    const v = emptyFormValues();
    v.profile = { relationship: "Child", ssn: "123" };
    expect(buildPayload(v).profile).toEqual({ relationship: "Child" });
  });

  it("round-trips a server member through the form", () => {
    const m: FamilyMember = {
      id: "1", name: "Mia", date_of_birth: "2016-04-12", age: 10,
      profile: { relationship: "Child" }, interests: {}, social_needs: { belonging: 3 },
      psychological_profile: { temperament: { worry: 2 } },
      created_at: "", updated_at: "",
    };
    const p = buildPayload(toFormValues(m));
    expect(p.profile).toEqual({ relationship: "Child" });
    expect(p.psychological_profile).toEqual({ temperament: { worry: 2 } });
  });
});

describe("stepForErrorKey", () => {
  it("maps API error keys to wizard steps", () => {
    expect(stepForErrorKey("name")).toBe(0);
    expect(stepForErrorKey("profile.relationship")).toBe(0);
    expect(stepForErrorKey("interests.hobbies")).toBe(1);
    const idx = (id: string) => questions.sections.findIndex((s) => s.id === id);
    expect(stepForErrorKey("psychological_profile.communication.empathy")).toBe(idx("communication"));
    expect(stepForErrorKey("psychological_profile.wellbeing.stressors")).toBe(idx("wellbeing"));
    expect(stepForErrorKey("social_needs.belonging")).toBe(idx("needs"));
  });
});
