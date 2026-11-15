"use client";

import { useEffect, useRef, useState } from "react";
import { ArrowLeft, ArrowRight, Check, Loader2 } from "lucide-react";
import { FormProvider, useForm, useWatch, type FieldPath } from "react-hook-form";

import { QuestionField } from "@/components/profile/question-field";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { ApiError } from "@/lib/api";
import {
  buildPayload,
  stepForErrorKey,
  WIZARD_SECTIONS,
  type MemberFormValues,
  type MemberPayload,
} from "@/lib/family";
import { cn } from "@/lib/utils";

type Payload = MemberPayload;

function todayISO() {
  const d = new Date();
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

/** Drafts live in sessionStorage (cleared when the tab closes), never localStorage. */
function loadDraft(key: string | undefined): MemberFormValues | null {
  if (!key) return null;
  try {
    const raw = window.sessionStorage.getItem(key);
    return raw ? (JSON.parse(raw) as MemberFormValues) : null;
  } catch {
    return null;
  }
}

export function MemberForm({
  initial,
  submitLabel,
  draftKey,
  onSubmit,
  onCancel,
}: {
  initial: MemberFormValues;
  submitLabel: string;
  /** When set, in-progress answers are kept in sessionStorage under this key. */
  draftKey?: string;
  onSubmit: (payload: Payload) => Promise<void>;
  onCancel: () => void;
}) {
  const [step, setStep] = useState(0);
  const [formError, setFormError] = useState<string | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);

  const form = useForm<MemberFormValues>({
    defaultValues: loadDraft(draftKey) ?? initial,
    mode: "onTouched",
  });
  const {
    register,
    control,
    handleSubmit,
    trigger,
    setError,
    formState: { errors, isSubmitting },
  } = form;

  // Keep a draft of new profiles so an accidental refresh doesn't lose a long form.
  const values = useWatch({ control });
  useEffect(() => {
    if (!draftKey) return;
    const timer = setTimeout(() => {
      try {
        window.sessionStorage.setItem(draftKey, JSON.stringify(values));
      } catch {
        /* storage full or unavailable */
      }
    }, 400);
    return () => clearTimeout(timer);
  }, [draftKey, values]);

  // Move focus to the step heading when the step changes (screen readers + keyboard).
  useEffect(() => {
    headingRef.current?.focus();
  }, [step]);

  const section = WIZARD_SECTIONS[step];
  const last = step === WIZARD_SECTIONS.length - 1;

  const next = async () => {
    if (step === 0 && !(await trigger(["name", "date_of_birth"]))) return;
    setStep((s) => Math.min(s + 1, WIZARD_SECTIONS.length - 1));
  };

  const submit = handleSubmit(async (values) => {
    setFormError(null);
    try {
      await onSubmit(buildPayload(values));
      if (draftKey) window.sessionStorage.removeItem(draftKey);
    } catch (err) {
      if (err instanceof ApiError && err.fields && Object.keys(err.fields).length > 0) {
        const keys = Object.keys(err.fields);
        for (const k of keys) setError(k as FieldPath<MemberFormValues>, { type: "server", message: err.fields[k] });
        setStep(Math.min(...keys.map(stepForErrorKey)));
        setFormError("Please fix the highlighted answers.");
      } else {
        setFormError(err instanceof ApiError ? err.message : "Something went wrong. Please try again.");
      }
    }
  });

  return (
    <FormProvider {...form}>
      <form
        onSubmit={(e) => {
          // Only the final step submits; Enter on earlier steps moves forward instead.
          e.preventDefault();
          if (last) void submit(e);
          else void next();
        }}
        noValidate
        className="space-y-6"
      >
        <nav aria-label="Progress">
          <p className="mb-2 text-sm text-muted-foreground" aria-live="polite">
            Step {step + 1} of {WIZARD_SECTIONS.length}
          </p>
          <ol className="flex gap-1.5">
            {WIZARD_SECTIONS.map((s, i) => (
              <li key={s.id} className="flex-1">
                <button
                  type="button"
                  onClick={() => (i <= step ? setStep(i) : undefined)}
                  disabled={i > step}
                  aria-current={i === step ? "step" : undefined}
                  aria-label={`${s.title}${i < step ? " (done)" : ""}`}
                  className={cn(
                    "h-2 w-full rounded-full transition-colors",
                    i < step ? "bg-primary/60" : i === step ? "bg-primary" : "bg-muted",
                  )}
                />
              </li>
            ))}
          </ol>
        </nav>

        <div>
          <h2 ref={headingRef} tabIndex={-1} className="text-xl font-semibold outline-none">
            {section.title}
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">{section.description}</p>
        </div>

        <div className="space-y-5">
          {step === 0 && (
            <>
              <FormField id="name" label="First name" error={errors.name?.message}>
                {(a11y) => (
                  <Input
                    {...a11y}
                    autoComplete="off"
                    maxLength={100}
                    {...register("name", {
                      validate: (v) => v.trim().length > 0 || "Enter a first name.",
                    })}
                  />
                )}
              </FormField>
              <FormField id="date_of_birth" label="Date of birth" error={errors.date_of_birth?.message}>
                {(a11y) => (
                  <Input
                    {...a11y}
                    type="date"
                    max={todayISO()}
                    min="1900-01-01"
                    {...register("date_of_birth", {
                      required: "Enter a date of birth.",
                      validate: (v) => v <= todayISO() || "Date of birth can't be in the future.",
                    })}
                  />
                )}
              </FormField>
            </>
          )}
          {section.fields.map((f) => (
            <QuestionField key={`${section.id}.${f.key}`} section={section} field={f} control={control} />
          ))}
        </div>

        {formError && (
          <p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {formError}
          </p>
        )}

        <div className="flex flex-col-reverse gap-2 border-t pt-4 sm:flex-row sm:items-center sm:justify-between">
          <Button type="button" variant="ghost" onClick={onCancel} disabled={isSubmitting}>
            Cancel
          </Button>
          <div className="flex gap-2">
            {step > 0 && (
              <Button type="button" variant="outline" className="flex-1 sm:flex-none" onClick={() => setStep((s) => s - 1)} disabled={isSubmitting}>
                <ArrowLeft aria-hidden /> Back
              </Button>
            )}
            {last ? (
              <Button type="submit" className="flex-1 sm:flex-none" disabled={isSubmitting}>
                {isSubmitting ? <Loader2 className="animate-spin" aria-hidden /> : <Check aria-hidden />}
                {submitLabel}
              </Button>
            ) : (
              <Button type="button" className="flex-1 sm:flex-none" onClick={() => void next()}>
                Next <ArrowRight aria-hidden />
              </Button>
            )}
          </div>
        </div>
      </form>
    </FormProvider>
  );
}
