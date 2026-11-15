import raw from "./profile-questions.json";

// Typed view over lib/profile-questions.json, which is also embedded by the Go
// server for validation and prompt building. Edit the JSON, not this file.

export type FieldType = "text" | "textarea" | "select" | "bool" | "scale" | "list";

export interface Field {
  key: string;
  label: string;
  type: FieldType;
  hint?: string;
  prompt: string;
  low?: string;
  high?: string;
  options?: string[];
  showIf?: { key: string; equals: unknown };
}

export interface Section {
  id: string;
  title: string;
  description: string;
  /** JSONB column on the family member: profile | interests | psychological_profile | social_needs */
  store: "profile" | "interests" | "psychological_profile" | "social_needs";
  /** Optional nested object inside the column. */
  group?: string;
  fields: Field[];
}

export interface ProfileQuestions {
  version: number;
  scale: { min: number; max: number };
  sections: Section[];
}

export const questions = raw as unknown as ProfileQuestions;

/** Form field name (dot path) for a question, matching the API payload shape. */
export function fieldName(section: Section, field: Field): string {
  return section.group ? `${section.store}.${section.group}.${field.key}` : `${section.store}.${field.key}`;
}
