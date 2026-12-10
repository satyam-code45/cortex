"use client";

import { useEffect, useState } from "react";

import { BrandIcon, type Brand } from "@/components/BrandIcons";

// A word that rolls through the sources, each in its own colour with its mark.
// The live region is off: the full list is in the sr-only text, so a screen
// reader is not interrupted every two seconds. Still under reduced motion.
const ITEMS: { key: Brand; label: string; color: string }[] = [
  { key: "jira", label: "Jira", color: "#2684FF" },
  { key: "notion", label: "Notion", color: "var(--foreground)" },
  { key: "gmail", label: "Gmail", color: "#EA4335" },
];

export default function RotatingWord() {
  const [i, setI] = useState(0);
  useEffect(() => {
    if (window.matchMedia?.("(prefers-reduced-motion: reduce)").matches) return;
    const t = setInterval(() => setI((n) => (n + 1) % ITEMS.length), 2200);
    return () => clearInterval(t);
  }, []);

  return (
    <span className="relative inline-grid align-bottom">
      <span className="sr-only">Jira, Notion and Gmail</span>
      {ITEMS.map((it, k) => (
        <span
          key={it.key}
          aria-hidden="true"
          data-state={k === i ? "in" : k === (i + ITEMS.length - 1) % ITEMS.length ? "out" : "wait"}
          className="cx-roll col-start-1 row-start-1 inline-flex items-center gap-2 whitespace-nowrap"
          style={{ color: it.color }}
        >
          <BrandIcon name={it.key} className="size-[0.8em]" />
          {it.label}
        </span>
      ))}
    </span>
  );
}
