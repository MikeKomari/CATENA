import type { NextConfig } from "next";

// ADR 0009: the static dev session must never run in production.
if (process.env.APP_ENV === "production" && process.env.DEV_SESSION_TOKEN) {
  throw new Error("DEV_SESSION_TOKEN must not be set when APP_ENV=production");
}

const nextConfig: NextConfig = {
  output: "standalone",
  poweredByHeader: false,
  reactStrictMode: true,
  experimental: {
    // Ingest batches can be up to 3.5 MB; the API enforces the real limit.
    proxyClientMaxBodySize: "4mb",
  },
  async headers() {
    return [
      {
        source: "/:path*",
        headers: [
          { key: "X-Content-Type-Options", value: "nosniff" },
          { key: "X-Frame-Options", value: "DENY" },
          { key: "Referrer-Policy", value: "same-origin" },
        ],
      },
    ];
  },
};

export default nextConfig;
