// Routes a signed-out visitor may stay on. The app header is hidden here.
const PUBLIC_PREFIXES = ["/login", "/guide", "/privacy", "/terms"];

export function isPublicPath(pathname: string): boolean {
  return PUBLIC_PREFIXES.some((p) => pathname === p || pathname.startsWith(p + "/"));
}
