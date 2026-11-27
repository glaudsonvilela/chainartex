/** @type {import('next').NextConfig} */
const nextConfig = {
  reactStrictMode: true,
  output: "standalone",
  distDir: process.env.CHAINARTEX_NEXT_DIR || ".next",
};

export default nextConfig;
