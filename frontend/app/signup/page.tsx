"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter, useSearchParams } from "next/navigation";
import { zodResolver } from "@hookform/resolvers/zod";
import { Loader2 } from "lucide-react";
import { useForm } from "react-hook-form";
import { z } from "zod";

import { AuthShell } from "@/components/auth-shell";
import { PasswordInput } from "@/components/password-input";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { Input } from "@/components/ui/input";
import { useAuth } from "@/lib/auth";
import { applyApiError } from "@/lib/form-errors";
import { safeNext } from "@/lib/safe-redirect";
import { useDocumentTitle } from "@/lib/use-document-title";

const schema = z.object({
  name: z.string().trim().min(1, "Enter your name.").max(100, "Name is too long."),
  email: z.string().trim().email("Enter a valid email address."),
  password: z.string().min(8, "Use at least 8 characters.").max(128, "Password is too long."),
});
type Values = z.infer<typeof schema>;

function SignUpForm() {
  useDocumentTitle("Create account");
  const { signUp, status } = useAuth();
  const router = useRouter();
  const next = safeNext(useSearchParams().get("next"));
  const [formError, setFormError] = useState<string | null>(null);
  const {
    register,
    handleSubmit,
    setError,
    formState: { errors, isSubmitting },
  } = useForm<Values>({ resolver: zodResolver(schema) });

  useEffect(() => {
    if (status === "authed") router.replace(next);
  }, [status, next, router]);

  const onSubmit = handleSubmit(async (v) => {
    setFormError(null);
    try {
      await signUp(v.name.trim(), v.email.trim(), v.password);
      router.replace(next);
    } catch (err) {
      setFormError(applyApiError(err, setError));
    }
  });

  return (
    <AuthShell
      title="Create your account"
      description="Your email is your username. You can add more details later in your profile."
      footer={
        <>
          Already have an account?{" "}
          <Link href="/signin/" className="font-medium text-primary underline-offset-4 hover:underline">
            Sign in
          </Link>
        </>
      }
    >
      <form onSubmit={onSubmit} noValidate className="space-y-4">
        <FormField id="name" label="Name" error={errors.name?.message}>
          {(a11y) => <Input {...a11y} autoComplete="name" {...register("name")} />}
        </FormField>
        <FormField id="email" label="Email" error={errors.email?.message}>
          {(a11y) => (
            <Input {...a11y} type="email" inputMode="email" autoComplete="email" autoCapitalize="none" {...register("email")} />
          )}
        </FormField>
        <FormField id="password" label="Password" hint="At least 8 characters." error={errors.password?.message}>
          {(a11y) => <PasswordInput {...a11y} autoComplete="new-password" {...register("password")} />}
        </FormField>
        {formError && (
          <p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {formError}
          </p>
        )}
        <Button type="submit" className="w-full" size="lg" disabled={isSubmitting}>
          {isSubmitting && <Loader2 className="animate-spin" aria-hidden />}
          Create account
        </Button>
      </form>
    </AuthShell>
  );
}

export default function SignUpPage() {
  // useSearchParams requires a Suspense boundary in a static export.
  return (
    <Suspense>
      <SignUpForm />
    </Suspense>
  );
}
