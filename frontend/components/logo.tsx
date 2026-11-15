import Link from "next/link";
import { HeartHandshake } from "lucide-react";

export function Logo({ href = "/" }: { href?: string }) {
  return (
    <Link href={href} className="flex items-center gap-2 rounded-lg font-semibold tracking-tight" aria-label="Feelio home">
      <span className="flex size-8 items-center justify-center rounded-lg bg-primary text-primary-foreground">
        <HeartHandshake className="size-5" aria-hidden />
      </span>
      <span className="text-lg">Feelio</span>
    </Link>
  );
}
