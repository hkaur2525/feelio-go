export interface CaptionLine {
  id: number;
  role: "member" | "companion";
  text: string;
  /** A closed line is complete; the next fragment starts a new one. */
  closed: boolean;
}

const MAX_LINES = 3;

/**
 * Reduces transcription fragments (which arrive word by word) into display
 * lines: fragments from the same speaker extend the open line, a speaker change
 * or end of turn closes it, and only the most recent lines are kept.
 */
export function addCaption(lines: CaptionLine[], role: CaptionLine["role"], fragment: string): CaptionLine[] {
  const last = lines[lines.length - 1];
  if (last && !last.closed && last.role === role) {
    return [...lines.slice(0, -1), { ...last, text: last.text + fragment }];
  }
  const next: CaptionLine = { id: (last?.id ?? 0) + 1, role, text: fragment.trimStart(), closed: false };
  const closedPrev = last && !last.closed ? [...lines.slice(0, -1), { ...last, closed: true }] : lines;
  return [...closedPrev, next].slice(-MAX_LINES);
}

export function closeTurn(lines: CaptionLine[]): CaptionLine[] {
  const last = lines[lines.length - 1];
  if (!last || last.closed) return lines;
  return [...lines.slice(0, -1), { ...last, closed: true }];
}
