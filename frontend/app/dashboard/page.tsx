"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";

// /dashboard has no content of its own; send people to My Family.
export default function DashboardIndex() {
  const router = useRouter();
  useEffect(() => {
    router.replace("/dashboard/family/");
  }, [router]);
  return null;
}
