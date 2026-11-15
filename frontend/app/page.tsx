import Link from "next/link";
import { HeartHandshake, MessageCircleHeart, ShieldCheck, Users } from "lucide-react";

import { SiteHeader } from "@/components/site-header";
import { Button } from "@/components/ui/button";

const features = [
  {
    icon: Users,
    title: "Know each person",
    body: "Add a profile for each family member: interests, temperament and what helps them feel understood.",
  },
  {
    icon: MessageCircleHeart,
    title: "A friendly voice to talk to",
    body: "One tap starts a spoken conversation with a warm, patient AI companion that adapts to who is talking.",
  },
  {
    icon: HeartHandshake,
    title: "Gentle summaries for you",
    body: "After each call you get a short summary, the topics that came up and suggestions for follow-up.",
  },
  {
    icon: ShieldCheck,
    title: "Private by design",
    body: "We keep text transcripts and summaries only. Audio is never stored.",
  },
];

export default function HomePage() {
  return (
    <>
      <SiteHeader />
      <main id="main">
        <section className="mx-auto max-w-6xl px-4 pb-12 pt-12 sm:pt-20">
          <div className="max-w-2xl">
            <p className="mb-3 inline-flex rounded-full bg-secondary px-3 py-1 text-xs font-medium text-secondary-foreground">
              AI companion for families
            </p>
            <h1 className="text-4xl font-bold tracking-tight text-balance sm:text-6xl">
              A caring voice for every feeling.
            </h1>
            <p className="mt-5 text-lg text-muted-foreground text-pretty">
              Feelio helps children and family members talk about their day and their feelings with a friendly AI
              companion, while giving parents the context to support them.
            </p>
            <div className="mt-8 flex flex-col gap-3 sm:flex-row">
              <Button asChild size="lg">
                <Link href="/signup/">Get Started</Link>
              </Button>
              <Button asChild size="lg" variant="outline">
                <Link href="/signin/">Sign In</Link>
              </Button>
            </div>
          </div>
        </section>

        <section aria-labelledby="how" className="mx-auto max-w-6xl px-4 pb-16">
          <h2 id="how" className="sr-only">
            How Feelio works
          </h2>
          <ul className="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            {features.map(({ icon: Icon, title, body }) => (
              <li key={title} className="rounded-xl border bg-card p-5 shadow-sm">
                <span className="mb-3 flex size-10 items-center justify-center rounded-lg bg-secondary text-secondary-foreground">
                  <Icon className="size-5" aria-hidden />
                </span>
                <h3 className="font-semibold">{title}</h3>
                <p className="mt-1.5 text-sm text-muted-foreground">{body}</p>
              </li>
            ))}
          </ul>
        </section>
      </main>

      <footer className="border-t pb-safe">
        <div className="mx-auto max-w-6xl space-y-2 px-4 py-8 text-sm text-muted-foreground">
          <p>
            Feelio is an AI companion, not a licensed therapist, and does not provide medical advice or diagnosis. If
            someone is in immediate danger, contact local emergency services. In the US, call or text 988 for the
            Suicide &amp; Crisis Lifeline.
          </p>
          <p>&copy; {new Date().getFullYear()} Feelio</p>
        </div>
      </footer>
    </>
  );
}
