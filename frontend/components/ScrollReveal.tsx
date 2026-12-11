"use client";

import { useEffect } from "react";

// One observer for the whole page: marks each reveal target with .in the first
// time it scrolls into view. Styles live in globals.css.
const TARGETS = ".sb-words, [data-reveal], [data-reveal-children], [data-draw]";

export default function ScrollReveal() {
  useEffect(() => {
    const root = document.documentElement;
    const io = new IntersectionObserver(
      (entries) => {
        for (const e of entries) {
          if (!e.isIntersecting) continue;
          e.target.classList.add("in");
          io.unobserve(e.target);
        }
      },
      { rootMargin: "0px 0px -12% 0px" },
    );
    const watch = (scope: ParentNode) => scope.querySelectorAll(TARGETS).forEach((el) => io.observe(el));
    watch(document);
    // Elements React adds later (a tab switch, a live reload) are watched too,
    // or they would stay hidden.
    const mo = new MutationObserver((records) => {
      for (const r of records)
        r.addedNodes.forEach((n) => {
          if (!(n instanceof Element)) return;
          if (n.matches(TARGETS)) io.observe(n);
          watch(n);
        });
    });
    mo.observe(document.body, { childList: true, subtree: true });
    root.classList.add("reveal-ready");
    return () => {
      io.disconnect();
      mo.disconnect();
    };
  }, []);
  return null;
}
