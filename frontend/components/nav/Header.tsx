"use client";

// The app-wide header. Hidden on /login.

import { isPublicPath } from "@/lib/publicPaths";
import Link from "next/link";
import { usePathname } from "next/navigation";
import { LogOut, Settings } from "lucide-react";

import { ThemeToggle } from "@/components/ThemeToggle";
import { Button } from "@/components/ui/button";
import { logout } from "@/lib/api";
import type { Me } from "@/lib/types";
import { cn } from "@/lib/utils";

// Sources is listed only where an indexed corpus exists.
const navItems = [
  { href: "/", label: "Chat" },
  { href: "/sources", label: "Sources", needsIndex: true },
  { href: "/actions", label: "Actions" },
  { href: "/connections", label: "Connections" },
];

export function Header({
  me,
  indexingAvailable,
}: {
  me: Me | null;
  // undefined while probing; Sources appears only on a positive answer.
  indexingAvailable?: boolean;
}) {
  const pathname = usePathname();
  if (isPublicPath(pathname)) return null;

  const items = navItems.filter((item) => indexingAvailable || !item.needsIndex);

  const signOut = async () => {
    try {
      await logout();
    } finally {
      // Hard navigation drops all client state from the ended session.
      window.location.assign("/login");
    }
  };

  const link = (href: string) =>
    cn(
      "rounded-lg px-3 py-1.5 text-sm transition-colors",
      pathname === href
        ? "bg-accent text-foreground"
        : "text-muted-foreground hover:bg-accent/60 hover:text-foreground",
    );

  return (
    <header className="flex shrink-0 flex-wrap items-center gap-x-6 border-b border-border bg-background/80 px-4 backdrop-blur sm:px-6 md:h-14 md:flex-nowrap">
      <Link href="/login" className="flex h-14 items-center gap-2.5" aria-label="Crossread home page" title="Crossread home page">
        <CrossreadMark />
        <span className="text-[15px] font-medium">Crossread</span>
      </Link>
      <nav className="order-last -mx-4 flex w-[calc(100%+2rem)] items-center gap-1 overflow-x-auto border-t border-border px-3 py-2 [scrollbar-width:none] md:order-none md:mx-0 md:w-auto md:overflow-visible md:border-0 md:p-0" aria-label="Main">
        {items.map((item) => (
          <Link key={item.href} href={item.href} className={cn(link(item.href), "shrink-0")} aria-current={pathname === item.href ? "page" : undefined}>
            {item.label}
          </Link>
        ))}
      </nav>
      <div className="ml-auto flex items-center gap-1.5">
        <ThemeToggle />
        {me && (
          <>
            <Link href="/settings" className={cn(link("/settings"), "flex items-center gap-1.5")} aria-current={pathname === "/settings" ? "page" : undefined}>
              <Settings className="size-4 sm:hidden" aria-hidden="true" />
              <span className="max-sm:sr-only">Settings</span>
            </Link>
            <span className="mx-1 hidden h-5 w-px bg-border sm:block" aria-hidden="true" />
            <span className="flex items-center gap-2 pl-1" title={me.email}>
              {me.avatar_url ? (
                // next/image would need a remotePatterns allowlist for no gain on a 28px avatar.
                // eslint-disable-next-line @next/next/no-img-element
                <img src={me.avatar_url} alt="" className="size-7 rounded-full" referrerPolicy="no-referrer" />
              ) : (
                <span className="flex size-7 items-center justify-center rounded-full bg-accent text-xs font-medium uppercase">
                  {(me.name || me.email).slice(0, 1)}
                </span>
              )}
              <span className="hidden max-w-[22ch] truncate text-sm text-muted-foreground lg:inline">
                {me.name || me.email}
              </span>
            </span>
            <Button variant="ghost" size="sm" onClick={signOut} className="text-muted-foreground" aria-label="Log out">
              <LogOut className="size-3.5" />
              <span className="hidden sm:inline">Log out</span>
            </Button>
          </>
        )}
      </div>
    </header>
  );
}

// Sources feeding one answer: the product in a 16px mark. Same shape as app/icon.svg.
export function CrossreadMark({ className = "" }: { className?: string }) {
  return (
    <span className={cn("flex size-7 items-center justify-center rounded-lg bg-foreground text-background", className)}>
      <svg viewBox="0 0 64 64" className="size-4" fill="none" strokeWidth="6.5" strokeLinecap="round" aria-hidden="true">
        <path d="M14 16C25 16 26 32 34 32M14 48C25 48 26 32 34 32" stroke="currentColor" />
        <path d="M30 32h12" stroke="#ec7a1c" />
        <circle cx="48" cy="32" r="8.5" fill="#ec7a1c" />
      </svg>
    </span>
  );
}
