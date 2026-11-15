import { questions, type Section } from "@/lib/profile-questions";

type Obj = Record<string, unknown>;

export interface FamilyMember {
  id: string;
  name: string;
  date_of_birth: string;
  age: number;
  profile: Obj;
  interests: Obj;
  psychological_profile: Obj;
  social_needs: Obj;
  created_at: string;
  updated_at: string;
}

export interface FamilyList {
  items: FamilyMember[];
  limit: number;
}

/** Shape of the member form (and, after pruning, of the API request body). */
export interface MemberFormValues {
  name: string;
  date_of_birth: string;
  profile: Obj;
  interests: Obj;
  psychological_profile: Record<string, Obj>;
  social_needs: Obj;
}

type MemberStore = "profile" | "interests" | "psychological_profile" | "social_needs";

export const WIZARD_SECTIONS: Section[] = questions.sections;

export function emptyFormValues(): MemberFormValues {
  return {
    name: "",
    date_of_birth: "",
    profile: {},
    interests: {},
    psychological_profile: { temperament: {}, communication: {}, wellbeing: {} },
    social_needs: {},
  };
}

export function toFormValues(m: FamilyMember): MemberFormValues {
  const psych = (m.psychological_profile ?? {}) as Record<string, Obj>;
  return {
    name: m.name,
    date_of_birth: m.date_of_birth,
    profile: { ...(m.profile ?? {}) },
    interests: { ...(m.interests ?? {}) },
    psychological_profile: {
      temperament: { ...(psych.temperament ?? {}) },
      communication: { ...(psych.communication ?? {}) },
      wellbeing: { ...(psych.wellbeing ?? {}) },
    },
    social_needs: { ...(m.social_needs ?? {}) },
  };
}

function isEmpty(v: unknown): boolean {
  return v === undefined || v === null || v === "" || (Array.isArray(v) && v.length === 0) || Number.isNaN(v);
}

/** Request body for POST/PUT /family-members. */
export interface MemberPayload {
  name: string;
  date_of_birth: string;
  profile: Obj;
  interests: Obj;
  psychological_profile: Obj;
  social_needs: Obj;
}

/**
 * Builds the API payload from form values: keeps only questions defined in the
 * shared config (so stale keys never reach the server) and drops empty answers.
 */
export function buildPayload(values: MemberFormValues): MemberPayload {
  const out = { profile: {}, interests: {}, psychological_profile: {}, social_needs: {} } as Record<MemberStore, Obj>;

  for (const section of questions.sections) {
    const src: Obj =
      section.group === undefined
        ? ((values[section.store] as Obj) ?? {})
        : (((values[section.store] as Record<string, Obj>) ?? {})[section.group] ?? {});
    const picked: Obj = {};
    for (const f of section.fields) {
      // Hidden conditional answers (e.g. grade when not a student) are not sent.
      if (f.showIf && src[f.showIf.key] !== f.showIf.equals) continue;
      const v = src[f.key];
      if (!isEmpty(v)) picked[f.key] = typeof v === "string" ? v.trim() : v;
    }
    if (section.group === undefined) {
      Object.assign(out[section.store], picked);
    } else if (Object.keys(picked).length > 0) {
      out[section.store][section.group] = picked;
    }
  }

  return {
    name: values.name.trim(),
    date_of_birth: values.date_of_birth,
    ...out,
  };
}

/** Which wizard step an API error key such as "psychological_profile.temperament.worry" belongs to. */
export function stepForErrorKey(key: string): number {
  if (key === "name" || key === "date_of_birth") return 0;
  const parts = key.split(".");
  const idx = questions.sections.findIndex((s) =>
    s.group
      ? parts[0] === s.store && parts[1] === s.group
      : parts[0] === s.store && s.fields.some((f) => f.key === parts[1]),
  );
  return idx === -1 ? 0 : idx;
}

export function relationshipOf(m: FamilyMember): string | null {
  const v = m.profile?.relationship;
  return typeof v === "string" ? v : null;
}

export function gradeOf(m: FamilyMember): string | null {
  return m.profile?.is_student === true && typeof m.profile.grade === "string" ? m.profile.grade : null;
}
