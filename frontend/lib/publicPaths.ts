// Routes a signed-out visitor may stay on: the landing and sign-in pages, and
// the guide and legal pages they link to. Everywhere else a 401 sends them to
// /login, and the app header (which assumes a session) is hidden here.
const PUBLIC_PREFIXES = ["/login", "/guide", "/privacy", "/terms"];

export function isPublicPath(pathname: string): boolean {
  return PUBLIC_PREFIXES.some((p) => pathname === p || pathname.startsWith(p + "/"));
}
