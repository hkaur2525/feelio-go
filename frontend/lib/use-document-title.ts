import { useEffect } from "react";

/**
 * Sets the tab/page title. Pages here are client components in a static export, so
 * they can't export `metadata`; a distinct title per screen helps screen-reader
 * users and browser history (WCAG 2.4.2).
 */
export function useDocumentTitle(title: string) {
  useEffect(() => {
    document.title = `${title} | Feelio`;
  }, [title]);
}
