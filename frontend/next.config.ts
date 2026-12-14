import type { NextConfig } from "next";

// Sent on every page: no other site may frame these pages (clickjacking), the
// browser must trust declared content types, and links to other sites carry
// only the origin.
const securityHeaders = [
  { key: "X-Frame-Options", value: "DENY" },
  { key: "Content-Security-Policy", value: "frame-ancestors 'none'" },
  { key: "X-Content-Type-Options", value: "nosniff" },
  { key: "Referrer-Policy", value: "strict-origin-when-cross-origin" },
];

const nextConfig: NextConfig = {
  // next dev otherwise writes agent-docs overlay files (AGENTS.md and friends)
  // into frontend/ on every run. This repository maintains its own agent
  // instructions at the root, so a generated per-directory copy would compete
  // with them and churn in every diff.
  agentRules: false,
  async headers() {
    return [{ source: "/:path*", headers: securityHeaders }];
  },
  // With API_PROXY_TARGET set, /api/* is forwarded to the Go API so the browser
  // sees one site: auth cookies stay first-party, which Firefox and Safari need.
  // Point NEXT_PUBLIC_API_URL at this site's own origin to use it.
  async rewrites() {
    const target = process.env.API_PROXY_TARGET?.replace(/\/+$/, "");
    return target ? [{ source: "/api/:path*", destination: `${target}/api/:path*` }] : [];
  },
};

export default nextConfig;
