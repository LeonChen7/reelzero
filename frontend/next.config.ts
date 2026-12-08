import type { NextConfig } from "next";

// Where the go-zero gateway and the observability endpoints live. Defaults match
// `bash deploy/scripts/run-local.sh` + `make infra-up` on the same machine.
const GATEWAY_URL = process.env.GATEWAY_URL ?? "http://127.0.0.1:8888";

const nextConfig: NextConfig = {
  // Same-origin proxy: the browser talks to /api/*, Next forwards to the gateway.
  // Cookies stay first-party and the traceparent response header stays readable.
  // A fallback rewrite runs after every route, dynamic ones included, so the
  // handlers under app/api/xray win and everything else goes to the gateway.
  async rewrites() {
    return { beforeFiles: [], afterFiles: [], fallback: [{ source: "/api/:path*", destination: `${GATEWAY_URL}/:path*` }] };
  },
  images: { unoptimized: true },
};

export default nextConfig;
