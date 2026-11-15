"use client";

import { Suspense } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";

import { MemberForm } from "@/components/profile/member-form";
import { PageHeader } from "@/components/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { emptyFormValues, toFormValues } from "@/lib/family";
import { useFamilyMember, useSaveFamilyMember } from "@/lib/queries";
import { useDocumentTitle } from "@/lib/use-document-title";

function EditMember() {
  useDocumentTitle("Family member");
  const router = useRouter();
  const id = useSearchParams().get("id");
  const isEdit = Boolean(id);
  const { data, isPending, error } = useFamilyMember(id);
  const save = useSaveFamilyMember(id);

  const back = () => router.push("/dashboard/family/");

  if (isEdit && isPending) {
    return <Skeleton className="h-96" role="status" aria-label="Loading profile" />;
  }
  if (isEdit && error) {
    return (
      <div role="alert" className="rounded-xl border border-destructive/40 bg-destructive/5 p-6 text-center">
        <p className="text-sm">
          {error instanceof ApiError && error.status === 404 ? "We couldn't find that family member." : "Couldn't load this profile."}
        </p>
        <Button className="mt-3" variant="outline" onClick={back}>
          Back to My Family
        </Button>
      </div>
    );
  }

  return (
    <>
      <PageHeader
        title={isEdit ? `Edit ${data?.name ?? "profile"}` : "Add a family member"}
        description="Answer what you can. Everything except name and date of birth is optional."
      />
      <Card className="max-w-2xl">
        <CardContent className="pt-5 sm:pt-6">
          <MemberForm
            // Remount when switching between members so defaults reset.
            key={id ?? "new"}
            initial={data ? toFormValues(data) : emptyFormValues()}
            draftKey={isEdit ? undefined : "feelio.draft.new-member"}
            submitLabel={isEdit ? "Save changes" : "Add family member"}
            onCancel={back}
            onSubmit={async (payload) => {
              const m = await save.mutateAsync(payload);
              toast.success(isEdit ? "Profile saved." : `${m.name} was added.`);
              back();
            }}
          />
        </CardContent>
      </Card>
    </>
  );
}

export default function EditMemberPage() {
  return (
    <Suspense>
      <EditMember />
    </Suspense>
  );
}
