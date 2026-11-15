"use client";

import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { Loader2 } from "lucide-react";
import { useForm } from "react-hook-form";
import { toast } from "sonner";
import { z } from "zod";

import { PageHeader } from "@/components/page-header";
import { PasswordInput } from "@/components/password-input";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { FormField } from "@/components/ui/form-field";
import { Input, Textarea } from "@/components/ui/input";
import { api } from "@/lib/api";
import { useAuth } from "@/lib/auth";
import { applyApiError } from "@/lib/form-errors";
import type { AuthResponse, User } from "@/lib/types";
import { useDocumentTitle } from "@/lib/use-document-title";

const profileSchema = z.object({
  name: z.string().trim().min(1, "Enter your name.").max(100, "Name is too long."),
  phone: z.string().trim().max(40, "Too long."),
  country: z.string().trim().max(80, "Too long."),
  address: z.string().trim().max(500, "Too long."),
});
type ProfileValues = z.infer<typeof profileSchema>;

function ProfileForm({ user }: { user: User }) {
  const { setUser } = useAuth();
  const [formError, setFormError] = useState<string | null>(null);
  const {
    register,
    handleSubmit,
    setError,
    reset,
    formState: { errors, isSubmitting, isDirty },
  } = useForm<ProfileValues>({
    resolver: zodResolver(profileSchema),
    defaultValues: {
      name: user.name,
      phone: user.phone ?? "",
      country: user.country ?? "",
      address: user.address ?? "",
    },
  });

  const onSubmit = handleSubmit(async (v) => {
    setFormError(null);
    try {
      // Empty strings clear optional fields on the server.
      const updated = await api<User>("/me", { method: "PATCH", body: v });
      setUser(updated);
      reset({ name: updated.name, phone: updated.phone ?? "", country: updated.country ?? "", address: updated.address ?? "" });
      toast.success("Profile saved.");
    } catch (err) {
      setFormError(applyApiError(err, setError));
    }
  });

  return (
    <Card>
      <CardHeader>
        <CardTitle>Your details</CardTitle>
        <CardDescription>Only your name is required. The rest helps us tailor your account.</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={onSubmit} noValidate className="space-y-4">
          <FormField id="email" label="Email (username)">
            {(a11y) => <Input {...a11y} value={user.email} readOnly disabled />}
          </FormField>
          <FormField id="name" label="Name" error={errors.name?.message}>
            {(a11y) => <Input {...a11y} autoComplete="name" {...register("name")} />}
          </FormField>
          <div className="grid gap-4 sm:grid-cols-2">
            <FormField id="phone" label="Phone number" optional error={errors.phone?.message}>
              {(a11y) => <Input {...a11y} type="tel" inputMode="tel" autoComplete="tel" {...register("phone")} />}
            </FormField>
            <FormField id="country" label="Country" optional error={errors.country?.message}>
              {(a11y) => <Input {...a11y} autoComplete="country-name" {...register("country")} />}
            </FormField>
          </div>
          <FormField
            id="address"
            label="Address"
            optional
            hint="Your country helps us show the right crisis line during calls."
            error={errors.address?.message}
          >
            {(a11y) => <Textarea {...a11y} autoComplete="street-address" {...register("address")} />}
          </FormField>
          {formError && (
            <p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {formError}
            </p>
          )}
          <Button type="submit" disabled={isSubmitting || !isDirty}>
            {isSubmitting && <Loader2 className="animate-spin" aria-hidden />}
            Save changes
          </Button>
        </form>
      </CardContent>
    </Card>
  );
}

const passwordSchema = z.object({
  current_password: z.string().min(1, "Enter your current password."),
  new_password: z.string().min(8, "Use at least 8 characters.").max(128, "Password is too long."),
});
type PasswordValues = z.infer<typeof passwordSchema>;

function PasswordForm() {
  const { adoptAuth } = useAuth();
  const [formError, setFormError] = useState<string | null>(null);
  const {
    register,
    handleSubmit,
    setError,
    reset,
    formState: { errors, isSubmitting },
  } = useForm<PasswordValues>({ resolver: zodResolver(passwordSchema) });

  const onSubmit = handleSubmit(async (v) => {
    setFormError(null);
    try {
      // The server signs out other devices and returns a fresh token for this one.
      adoptAuth(await api<AuthResponse>("/auth/change-password", { method: "POST", body: v }));
      reset();
      toast.success("Password changed. Other devices were signed out.");
    } catch (err) {
      setFormError(applyApiError(err, setError));
    }
  });

  return (
    <Card>
      <CardHeader>
        <CardTitle>Change password</CardTitle>
        <CardDescription>Changing your password signs you out on all other devices.</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={onSubmit} noValidate className="space-y-4">
          <FormField id="current_password" label="Current password" error={errors.current_password?.message}>
            {(a11y) => <PasswordInput {...a11y} autoComplete="current-password" {...register("current_password")} />}
          </FormField>
          <FormField id="new_password" label="New password" error={errors.new_password?.message}>
            {(a11y) => <PasswordInput {...a11y} autoComplete="new-password" {...register("new_password")} />}
          </FormField>
          {formError && (
            <p role="alert" className="rounded-lg bg-destructive/10 p-3 text-sm text-destructive">
              {formError}
            </p>
          )}
          <Button type="submit" variant="secondary" disabled={isSubmitting}>
            {isSubmitting && <Loader2 className="animate-spin" aria-hidden />}
            Update password
          </Button>
        </form>
      </CardContent>
    </Card>
  );
}

export default function ProfilePage() {
  useDocumentTitle("Profile");
  const { user } = useAuth();
  if (!user) return null;
  return (
    <>
      <PageHeader title="Profile" description="Manage your account details." />
      <div className="grid gap-6 lg:grid-cols-2">
        {/* key resets the form when the user object is replaced (e.g. after save) */}
        <ProfileForm key={user.id} user={user} />
        <PasswordForm />
      </div>
    </>
  );
}
