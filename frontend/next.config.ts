import path from "node:path";
import type { NextConfig } from "next";

// Static export: `next build` writes plain HTML/JS/CSS to ./out, which the Go
// server embeds (see ../frontend/embed.go). Every route is a real static page and
// uses query params instead of dynamic segments, e.g. /dashboard/talk/?memberId=...
const nextConfig: NextConfig = {
  output: "export",
  trailingSlash: true,
  images: { unoptimized: true },
  reactStrictMode: true,
  // A parent directory (HeadAudio) has its own package-lock.json; pin the root so
  // Next doesn't pick the wrong workspace.
  turbopack: { root: path.resolve(__dirname) },
};

export default nextConfig;
