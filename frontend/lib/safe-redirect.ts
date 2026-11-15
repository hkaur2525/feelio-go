/**
 * Returns `next` only if it is an in-app absolute path (prevents open redirects
 * such as //evil.com or https://evil.com); otherwise the fallback.
 */
export function safeNext(next: string | null | undefined, fallback = "/dashboard/"): string {
  if (!next) return fallback;
  if (!next.startsWith("/") || next.startsWith("//") || next.includes("\\")) return fallback;
  return next;
}
