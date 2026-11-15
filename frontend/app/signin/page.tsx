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
  email: z.string().trim().email("Enter a valid email address."),
  password: z.string().min(1, "Enter your password."),
});
type Values = z.infer<typeof schema>;

function SignInForm() {
  useDocumentTitle("Sign in");
  const { signIn, status } = useAuth();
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
      await signIn(v.email.trim(), v.password);
      router.replace(next);
    } catch (err) {
      setFormError(applyApiError(err, setError));
    }
  });

  return (
    <AuthShell
      title="Welcome back"
      description="Sign in with your email and password."
      footer={
        <>
          New to Feelio?{" "}
          <Link href="/signup/" className="font-medium text-primary underline-offset-4 hover:underline">
            Create an account
          </Link>
        </>
      }
    >
      <form onSubmit={onSubmit} noValidate className="space-y-4">
        <FormField id="email" label="Email" error={errors.email?.message}>
          {(a11y) => (
            <Input {...a11y} type="email" inputMode="email" autoComplete="username" autoCapitalize="none" {...register("email")} />
          )}
        </FormField>
        <FormField id="password" label="Password" error={errors.password?.message}>
          {(a11y) => <PasswordInput {...a11y} autoComplete="current-password" {...register("password")} />}
        </FormField>
        {formError && (
          <p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
            {formError}
          </p>
        )}
        <Button type="submit" className="w-full" size="lg" disabled={isSubmitting}>
          {isSubmitting && <Loader2 className="animate-spin" aria-hidden />}
          Sign in
        </Button>
      </form>
    </AuthShell>
  );
}

export default function SignInPage() {
  return (
    <Suspense>
      <SignInForm />
    </Suspense>
  );
}
