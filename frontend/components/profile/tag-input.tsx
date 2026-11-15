"use client";

import { useState } from "react";
import { Plus, X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";

const MAX_ITEMS = 20;
const MAX_LEN = 80;

/** Free-text list entry: type and press Enter (or Add) to create a chip. */
export function TagInput({
  id,
  value,
  onChange,
  label,
  ...a11y
}: {
  id: string;
  value: string[];
  onChange: (v: string[]) => void;
  label: string;
  "aria-invalid"?: boolean;
  "aria-describedby"?: string;
}) {
  const [draft, setDraft] = useState("");

  const add = () => {
    const t = draft.trim().slice(0, MAX_LEN);
    if (!t || value.length >= MAX_ITEMS || value.some((v) => v.toLowerCase() === t.toLowerCase())) {
      setDraft("");
      return;
    }
    onChange([...value, t]);
    setDraft("");
  };

  return (
    <div className="space-y-2">
      <div className="flex gap-2">
        <Input
          id={id}
          value={draft}
          maxLength={MAX_LEN}
          enterKeyHint="done"
          placeholder="Type and press Enter"
          disabled={value.length >= MAX_ITEMS}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault(); // don't submit the surrounding form
              add();
            }
          }}
          onBlur={add}
          {...a11y}
        />
        <Button type="button" variant="secondary" size="icon" onClick={add} aria-label={`Add to ${label}`}>
          <Plus aria-hidden />
        </Button>
      </div>
      {value.length > 0 && (
        <ul className="flex flex-wrap gap-2" aria-label={label}>
          {value.map((item) => (
            <li key={item} className="flex items-center gap-1 rounded-full bg-secondary py-1 pl-3 pr-1 text-sm text-secondary-foreground">
              <span>{item}</span>
              <button
                type="button"
                className="flex size-7 items-center justify-center rounded-full hover:bg-background/60"
                onClick={() => onChange(value.filter((v) => v !== item))}
                aria-label={`Remove ${item}`}
              >
                <X className="size-3.5" aria-hidden />
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
