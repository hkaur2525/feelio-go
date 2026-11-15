"use client";

import { cn } from "@/lib/utils";

/**
 * 1 to 5 rating as a radio group with low/high anchor labels.
 * Each choice is a 44px+ touch target; selecting the chosen value again clears it.
 */
export function ScaleInput({
  name,
  label,
  low,
  high,
  value,
  min = 1,
  max = 5,
  onChange,
  error,
}: {
  name: string;
  label: string;
  low: string;
  high: string;
  value: number | undefined;
  min?: number;
  max?: number;
  onChange: (v: number | undefined) => void;
  error?: string;
}) {
  const options = Array.from({ length: max - min + 1 }, (_, i) => min + i);
  const errId = `${name}-error`;
  return (
    <fieldset className="space-y-2" aria-describedby={error ? errId : undefined}>
      <legend className="text-sm font-medium">{label}</legend>
      <div className="flex gap-2" role="radiogroup" aria-label={`${label}, from ${low} to ${high}`}>
        {options.map((n) => {
          const selected = value === n;
          return (
            <label
              key={n}
              className={cn(
                "flex h-11 flex-1 cursor-pointer items-center justify-center rounded-lg border text-sm font-medium transition-colors has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring",
                selected ? "border-primary bg-primary text-primary-foreground" : "bg-background hover:bg-muted",
              )}
            >
              <input
                type="radio"
                className="sr-only"
                name={name}
                value={n}
                checked={selected}
                onChange={() => onChange(n)}
                onClick={() => selected && onChange(undefined)}
              />
              {n}
            </label>
          );
        })}
      </div>
      <div className="flex justify-between text-xs text-muted-foreground" aria-hidden>
        <span>{low}</span>
        <span>{high}</span>
      </div>
      {error && (
        <p id={errId} role="alert" className="text-xs font-medium text-destructive">
          {error}
        </p>
      )}
    </fieldset>
  );
}
