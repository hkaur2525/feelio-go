"use client";

import { Controller, useWatch, type Control, type FieldPath } from "react-hook-form";

import { ScaleInput } from "@/components/profile/scale-input";
import { TagInput } from "@/components/profile/tag-input";
import { FormField } from "@/components/ui/form-field";
import { Input, Textarea } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { cn } from "@/lib/utils";
import type { MemberFormValues } from "@/lib/family";
import { fieldName, questions, type Field, type Section } from "@/lib/profile-questions";

/** Renders one question from the shared config, bound to react-hook-form. */
export function QuestionField({ section, field, control }: { section: Section; field: Field; control: Control<MemberFormValues> }) {
  const name = fieldName(section, field) as FieldPath<MemberFormValues>;
  const id = `q-${name.replaceAll(".", "-")}`;

  // Conditional questions (e.g. grade only for students) look at a sibling answer.
  const siblingName = field.showIf
    ? (fieldName(section, { ...field, key: field.showIf.key }) as FieldPath<MemberFormValues>)
    : name;
  const sibling = useWatch({ control, name: siblingName });
  if (field.showIf && sibling !== field.showIf.equals) return null;

  return (
    <Controller
      control={control}
      name={name}
      render={({ field: rhf, fieldState }) => {
        const error = fieldState.error?.message;
        switch (field.type) {
          case "scale":
            return (
              <ScaleInput
                name={id}
                label={field.label}
                low={field.low ?? ""}
                high={field.high ?? ""}
                min={questions.scale.min}
                max={questions.scale.max}
                value={typeof rhf.value === "number" ? rhf.value : undefined}
                onChange={rhf.onChange}
                error={error}
              />
            );
          case "bool":
            return (
              <fieldset className="space-y-1.5">
                <legend className="text-sm font-medium">{field.label}</legend>
                <div className="flex gap-2" role="radiogroup" aria-label={field.label}>
                  {[
                    { label: "Yes", v: true },
                    { label: "No", v: false },
                  ].map((o) => (
                    <label
                      key={o.label}
                      className={cn(
                        "flex h-11 min-w-20 cursor-pointer items-center justify-center rounded-lg border px-4 text-sm font-medium has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring",
                        rhf.value === o.v ? "border-primary bg-primary text-primary-foreground" : "bg-background hover:bg-muted",
                      )}
                    >
                      <input type="radio" className="sr-only" name={id} checked={rhf.value === o.v} onChange={() => rhf.onChange(o.v)} />
                      {o.label}
                    </label>
                  ))}
                </div>
                {error && <p role="alert" className="text-xs font-medium text-destructive">{error}</p>}
              </fieldset>
            );
          case "list":
            return (
              <FormField id={id} label={field.label} hint={field.hint ?? "Add as many as you like."} error={error}>
                {(a11y) => (
                  <TagInput
                    {...a11y}
                    label={field.label}
                    value={Array.isArray(rhf.value) ? (rhf.value as string[]) : []}
                    onChange={rhf.onChange}
                  />
                )}
              </FormField>
            );
          case "select":
            return (
              <FormField id={id} label={field.label} hint={field.hint} error={error}>
                {(a11y) => (
                  <Select {...a11y} value={typeof rhf.value === "string" ? rhf.value : ""} onChange={(e) => rhf.onChange(e.target.value)} onBlur={rhf.onBlur}>
                    <option value="">Choose…</option>
                    {field.options?.map((o) => (
                      <option key={o} value={o}>
                        {o}
                      </option>
                    ))}
                  </Select>
                )}
              </FormField>
            );
          case "textarea":
            return (
              <FormField id={id} label={field.label} hint={field.hint} optional error={error}>
                {(a11y) => (
                  <Textarea {...a11y} maxLength={2000} value={typeof rhf.value === "string" ? rhf.value : ""} onChange={rhf.onChange} onBlur={rhf.onBlur} />
                )}
              </FormField>
            );
          default:
            return (
              <FormField id={id} label={field.label} hint={field.hint} optional error={error}>
                {(a11y) => (
                  <Input {...a11y} maxLength={200} value={typeof rhf.value === "string" ? rhf.value : ""} onChange={rhf.onChange} onBlur={rhf.onBlur} />
                )}
              </FormField>
            );
        }
      }}
    />
  );
}
