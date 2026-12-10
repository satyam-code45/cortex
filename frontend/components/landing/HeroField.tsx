"use client";

import { useEffect, useRef } from "react";

// The hero's backdrop: a loose graph of documents drifting, linked when they
// come close, a few tinted in the source colours. Nodes near the pointer lean
// towards it. Drawn on one canvas, paused offscreen, still under reduced motion.
const TINTS = ["#2684FF", "#EA4335", "fg", "primary"];

export default function HeroField({ className = "", focus = "65% 40%" }: { className?: string; focus?: string }) {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = ref.current!;
    const ctx = canvas.getContext("2d")!;
    const still = !!window.matchMedia?.("(prefers-reduced-motion: reduce)")?.matches;
    let w = 0, h = 0, raf = 0, visible = true, frame = 0;
    let fg = "0,0,0", primary = "200,90,20", dark = false;
    const pointer = { x: -9999, y: -9999 };

    const rgb = (v: string) => {
      const el = document.createElement("i");
      el.style.color = v;
      document.body.appendChild(el);
      const m = getComputedStyle(el).color.match(/[\d.]+/g) ?? ["0", "0", "0"];
      el.remove();
      return m.slice(0, 3).join(",");
    };
    const readColours = () => {
      const s = getComputedStyle(document.documentElement);
      fg = rgb(s.getPropertyValue("--foreground"));
      primary = rgb(s.getPropertyValue("--primary"));
      dark = document.documentElement.classList.contains("dark");
    };

    type N = { x: number; y: number; vx: number; vy: number; r: number; tint: string | null };
    let nodes: N[] = [];
    const resize = () => {
      const dpr = Math.min(devicePixelRatio || 1, 2);
      w = canvas.clientWidth;
      h = canvas.clientHeight;
      canvas.width = w * dpr;
      canvas.height = h * dpr;
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      const count = Math.round(Math.min(90, (w * h) / 14000));
      nodes = Array.from({ length: count }, (_, i) => ({
        x: Math.random() * w,
        y: Math.random() * h,
        vx: (Math.random() - 0.5) * 0.45,
        vy: (Math.random() - 0.5) * 0.45,
        r: 1.5 + Math.random() * 1.8,
        tint: i % 5 === 0 ? TINTS[(i / 5) % TINTS.length] : null,
      }));
    };

    const colour = (t: string | null, a: number) => {
      if (!t || t === "fg") return `rgba(${fg},${a})`;
      if (t === "primary") return `rgba(${primary},${a})`;
      const n = parseInt(t.slice(1), 16);
      return `rgba(${n >> 16},${(n >> 8) & 255},${n & 255},${a})`;
    };

    const LINK = 150;
    const draw = () => {
      if (frame++ % 90 === 0) readColours(); // picks up a theme switch
      ctx.clearRect(0, 0, w, h);
      for (const n of nodes) {
        const dx = pointer.x - n.x, dy = pointer.y - n.y, d = Math.hypot(dx, dy);
        if (d < 200 && d > 1) { n.vx += (dx / d) * 0.012; n.vy += (dy / d) * 0.012; }
        // keep drifting at cruise speed: damp only what the pointer added
        const sp = Math.hypot(n.vx, n.vy);
        if (sp > 0.35) { n.vx *= 0.97; n.vy *= 0.97; }
        else if (sp < 0.12) { n.vx *= 1.05; n.vy *= 1.05; }
        n.x += n.vx; n.y += n.vy;
        if (n.x < -20) n.x = w + 20; if (n.x > w + 20) n.x = -20;
        if (n.y < -20) n.y = h + 20; if (n.y > h + 20) n.y = -20;
      }
      ctx.lineWidth = 1;
      for (let i = 0; i < nodes.length; i++) {
        for (let j = i + 1; j < nodes.length; j++) {
          const a = nodes[i], b = nodes[j];
          const d = Math.hypot(a.x - b.x, a.y - b.y);
          if (d > LINK) continue;
          ctx.strokeStyle = colour(a.tint ?? b.tint, (1 - d / LINK) * (a.tint || b.tint ? 0.6 : dark ? 0.34 : 0.24));
          ctx.beginPath(); ctx.moveTo(a.x, a.y); ctx.lineTo(b.x, b.y); ctx.stroke();
        }
      }
      for (const n of nodes) {
        ctx.fillStyle = colour(n.tint, n.tint ? 1 : dark ? 0.65 : 0.45);
        ctx.beginPath(); ctx.arc(n.x, n.y, n.tint ? n.r + 1 : n.r, 0, Math.PI * 2); ctx.fill();
      }
    };
    const loop = () => { draw(); if (visible) raf = requestAnimationFrame(loop); };

    readColours();
    resize();
    if (still) draw(); else loop();

    const ro = new ResizeObserver(() => { resize(); if (still) draw(); });
    ro.observe(canvas);
    const io = new IntersectionObserver(([e]) => {
      visible = e.isIntersecting;
      cancelAnimationFrame(raf);
      if (visible && !still) loop();
    });
    io.observe(canvas);
    const move = (e: PointerEvent) => {
      const r = canvas.getBoundingClientRect();
      pointer.x = e.clientX - r.left; pointer.y = e.clientY - r.top;
    };
    const leave = () => { pointer.x = pointer.y = -9999; };
    addEventListener("pointermove", move, { passive: true });
    document.addEventListener("pointerleave", leave);
    return () => {
      cancelAnimationFrame(raf); ro.disconnect(); io.disconnect();
      removeEventListener("pointermove", move); document.removeEventListener("pointerleave", leave);
    };
  }, []);

  return (
    <canvas
      ref={ref}
      aria-hidden="true"
      className={`pointer-events-none absolute inset-0 -z-10 h-full w-full ${className}`}
      style={{ maskImage: `radial-gradient(ellipse 75% 70% at ${focus}, #000 45%, transparent 85%)` }}
    />
  );
}
