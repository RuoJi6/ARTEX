import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";

// 静态导出：`NEXT_EXPORT=1 next build` 产出纯静态目录到 web/out，可直接丢进
// nginx web 根目录运行。开发(next dev)不设该变量，保留 /api 反代与热更新。
const isExport = process.env.NEXT_EXPORT === "1";
// Vercel demo：整站走 mock，无后端，无需 /api 反代。
const isMock = process.env.NEXT_PUBLIC_MOCK === "1";

function gitCommitBuildId() {
  try {
    return execFileSync("git", ["rev-parse", "--short", "HEAD"], {
      cwd: fileURLToPath(new URL("..", import.meta.url)),
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
    }).trim();
  } catch {
    return "artex";
  }
}

// BUILD_ID 会作为 .next/static/<id>/ 的目录名并写进产物 URL：只接受字母、数字、
// 点、下划线和连字符，且必须以字母或数字开头，避免 "/"、".."、空格等生成非法目录。
const buildIdPattern = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

function resolveBuildId() {
  const override = process.env.ARTEX_BUILD_ID;
  if (!override) return gitCommitBuildId();
  if (!buildIdPattern.test(override)) {
    throw new Error(
      `ARTEX_BUILD_ID 只能包含字母、数字、点、下划线和连字符，且必须以字母或数字开头：${JSON.stringify(override)}`,
    );
  }
  return override;
}

/** @type {import('next').NextConfig} */
const nextConfig = {
  // 避免父目录的 lockfile 影响根目录推断及资源路径生成。
  turbopack: { root: fileURLToPath(new URL(".", import.meta.url)) },
  reactCompiler: true,
  // 可复现构建：Next 每次 build 会随机生成 BUILD_ID，并写进 index.html 与 RSC payload 等
  // 300+ 个产物，导致同一份源码两次构建得到不同的二进制。默认取当前提交的短哈希：
  // 同一提交重复构建仍逐字节一致，不同提交不会共用同一个产物目录。可用 ARTEX_BUILD_ID
  // 显式覆盖（仅限字母、数字、点、下划线和连字符）；没有 .git 的源码包回退到 "artex"。
  generateBuildId: async () => resolveBuildId(),
  // 允许从局域网 IP 访问 dev 资源（HMR），按需增删。
  // dev 阶段放开任意 IPv4 来源访问 /_next/* 与 HMR（局域网 IP 变动也不受影响）。
  // 注意：Next 出于安全禁止裸 "*"，需用分段通配；"*.*.*.*" 匹配任意 IPv4。
  allowedDevOrigins: ["*.*.*.*"],
  compiler: {
    removeConsole: process.env.NODE_ENV === "production",
  },
  ...(isExport
    ? {
        // 纯静态导出：无 Node 运行时；图片不经优化；每个路由产出 <route>/index.html。
        output: "export",
        images: { unoptimized: true },
        trailingSlash: true,
      }
    : isMock
      ? {
          // Vercel mock demo：无后端，不需要 /api 反代。
          images: { unoptimized: true },
        }
      : {
          // 开发：把 /api/* 反代到 Go 后端（默认 :8787，可用 AUTOPENTEST_API 覆盖）。
          async rewrites() {
            const backend = process.env.AUTOPENTEST_API ?? "http://localhost:8787";
            return [{ source: "/api/:path*", destination: `${backend}/api/:path*` }];
          },
        }),
};

export default nextConfig;
