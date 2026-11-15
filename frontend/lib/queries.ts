import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { api } from "@/lib/api";
import type { FamilyList, FamilyMember } from "@/lib/family";

export const familyKeys = {
  all: ["family"] as const,
  detail: (id: string) => ["family", id] as const,
};

export function useFamilyList() {
  return useQuery({ queryKey: familyKeys.all, queryFn: () => api<FamilyList>("/family-members/") });
}

export function useFamilyMember(id: string | null) {
  return useQuery({
    queryKey: familyKeys.detail(id ?? ""),
    queryFn: () => api<FamilyMember>(`/family-members/${id}`),
    enabled: Boolean(id),
  });
}

export function useSaveFamilyMember(id: string | null) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (payload: unknown) =>
      id
        ? api<FamilyMember>(`/family-members/${id}`, { method: "PUT", body: payload })
        : api<FamilyMember>("/family-members/", { method: "POST", body: payload }),
    onSuccess: () => qc.invalidateQueries({ queryKey: familyKeys.all }),
  });
}

export function useDeleteFamilyMember() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api<void>(`/family-members/${id}`, { method: "DELETE" }),
    onSuccess: () => qc.invalidateQueries({ queryKey: familyKeys.all }),
  });
}
