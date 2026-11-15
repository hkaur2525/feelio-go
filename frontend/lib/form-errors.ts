import type { FieldValues, Path, UseFormSetError } from "react-hook-form";

import { ApiError } from "@/lib/api";

/**
 * Applies server-side field errors to a react-hook-form instance.
 * Returns a general message when the error isn't tied to a field.
 */
export function applyApiError<T extends FieldValues>(err: unknown, setError: UseFormSetError<T>): string | null {
  if (err instanceof ApiError) {
    if (err.fields && Object.keys(err.fields).length > 0) {
      for (const [field, message] of Object.entries(err.fields)) {
        setError(field as Path<T>, { type: "server", message });
      }
      return null;
    }
    return err.message;
  }
  return "Something went wrong. Please try again.";
}
