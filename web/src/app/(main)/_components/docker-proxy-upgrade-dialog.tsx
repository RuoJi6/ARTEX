"use client";

import * as React from "react";

import Link from "next/link";

import { CheckIcon, CopyIcon, ShieldAlertIcon, TerminalIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";

const DISMISS_KEY = "artex.dismiss_docker_proxy_upgrade";

export function resolveUpgradeTag(version?: string | null): string {
  const raw = (version ?? "").trim().replace(/^v(?=\d)/, "");
  return /^\d+\.\d+\.\d+$/.test(raw) ? `v${raw}` : "";
}

export function buildHostUpgradeCommands(tag: string) {
  const isSemver = /^v\d+\.\d+\.\d+$/.test(tag);
  const imageTag = isSemver ? tag : "latest";
  const rawRef = isSemver ? tag : "main";
  const gitCommand = `git pull --ff-only && ./update.sh --upgrade --tag ${imageTag} --skip-git-pull`;
  const syncCommand = [
    "(",
    "  set -e",
    "  mkdir -p scripts",
    "  if [ -f docker-compose.yml ]; then cp docker-compose.yml docker-compose.yml.bak; fi",
    "  for f in docker-compose.yml update.sh scripts/deploy-lib.sh scripts/artex-sandbox-firewall.sh; do",
    `    curl -fsSL "https://raw.githubusercontent.com/RuoJi6/ARTEX/${rawRef}/$f" -o "$f"`,
    "  done",
    "  chmod +x update.sh scripts/deploy-lib.sh scripts/artex-sandbox-firewall.sh",
    `) && ./update.sh --upgrade --tag ${imageTag} --skip-git-pull`,
  ].join("\n");
  return { gitCommand, syncCommand };
}

function readDismissed(): boolean {
  try {
    return typeof window !== "undefined" && window.sessionStorage.getItem(DISMISS_KEY) === "1";
  } catch {
    return false;
  }
}

function writeDismissed(dismissed: boolean) {
  try {
    if (typeof window === "undefined") return;
    if (dismissed) {
      window.sessionStorage.setItem(DISMISS_KEY, "1");
    } else {
      window.sessionStorage.removeItem(DISMISS_KEY);
    }
  } catch {
    // 忽略受限环境下的 sessionStorage 异常。
  }
}

/**
 * 仅当处于 Docker 沙箱模式且仍在使用旧版无认证 docker-socket-proxy（未配置 ARTEX_DOCKER_PROXY_TOKEN）时弹出。
 * 例如老用户通过页面内「一键更新」热升级主程序后，引导其在宿主机执行一次升级命令以切换至认证代理并安装防火墙规则；
 * 宿主机升级完成后 ARTEX_DOCKER_PROXY_TOKEN 自动就位，后端返回 docker_proxy_needs_upgrade=false，本弹窗不再出现。
 */
export function DockerProxyUpgradeDialog() {
  const { isEn } = useLiveTranslation();
  const L = React.useCallback((zh: string, en: string) => (isEn ? en : zh), [isEn]);
  const [open, setOpen] = React.useState(false);
  const [upgradeTag, setUpgradeTag] = React.useState("");
  const [copiedCmd, setCopiedCmd] = React.useState<"" | "git" | "sync">("");

  React.useEffect(() => {
    let alive = true;
    Promise.all([api.sandboxStatus(false), api.version().catch(() => null)])
      .then(([status, ver]) => {
        if (!alive) return;
        const resolved = resolveUpgradeTag(ver?.version);
        if (resolved) {
          setUpgradeTag(resolved);
        }
        if (status?.docker_proxy_needs_upgrade) {
          if (!readDismissed()) {
            setOpen(true);
          }
        } else {
          writeDismissed(false);
        }
      })
      .catch(() => {
        // 静默忽略检查失败，避免打扰正常使用。
      });
    return () => {
      alive = false;
    };
  }, []);

  const handleOpenChange = (next: boolean) => {
    setOpen(next);
    if (!next) {
      writeDismissed(true);
    }
  };

  const handleCopy = async (kind: "git" | "sync", cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedCmd(kind);
      toast.success(L("升级命令已复制", "Upgrade command copied"));
      window.setTimeout(() => setCopiedCmd((prev) => (prev === kind ? "" : prev)), 2000);
    } catch {
      toast.error(L("复制失败，请手动复制命令", "Copy failed, please copy manually"));
    }
  };

  if (!open) return null;

  const { gitCommand, syncCommand } = buildHostUpgradeCommands(upgradeTag);

  return (
    <Dialog open={open} onOpenChange={handleOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2 text-amber-700 dark:text-amber-400">
            <ShieldAlertIcon className="size-5 shrink-0" />
            {L(
              "请在宿主机完成一次安全升级（Docker 代理加固）",
              "Host Security Upgrade Required (Docker Proxy Hardening)",
            )}
          </DialogTitle>
          <DialogDescription className="text-left leading-relaxed">
            {L(
              "检测到当前仍在使用旧版无认证的 docker-socket-proxy。页面内「一键更新」只能替换容器内的 artex 主控程序，无法切换代理容器或写入宿主机防火墙规则。请在宿主机部署目录执行下方任一条命令完成整套升级，完成后本弹窗将自动消失：",
              "Your deployment is still running the legacy unauthenticated docker-socket-proxy. In-app updates only replace the artex control-plane binary and cannot switch the proxy container or apply host firewall rules. Run one of the commands below on your Docker host to finish hardening — this notice will disappear automatically once completed:",
            )}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-3.5 py-1">
          <div className="space-y-1.5">
            <p className="font-medium text-foreground text-xs">
              {L("方式一：git clone 部署目录", "Option 1: Git clone deployment")}
            </p>
            <div className="flex items-start justify-between gap-3 rounded-md border bg-muted/40 px-3 py-2.5">
              <div className="flex min-w-0 items-start gap-2">
                <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                  <code>{gitCommand}</code>
                </pre>
              </div>
              <Button
                size="sm"
                variant="outline"
                className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                onClick={() => void handleCopy("git", gitCommand)}
              >
                {copiedCmd === "git" ? (
                  <CheckIcon className="size-3.5 text-emerald-500" />
                ) : (
                  <CopyIcon className="size-3.5" />
                )}
                {copiedCmd === "git" ? L("已复制", "Copied") : L("复制命令", "Copy")}
              </Button>
            </div>
          </div>

          <div className="space-y-1.5">
            <p className="font-medium text-foreground text-xs">
              {L(
                "方式二：非 git 部署目录（自动备份旧编排并同步最新脚本）",
                "Option 2: Non-Git deployment (backs up compose and syncs latest scripts)",
              )}
            </p>
            <div className="flex items-start justify-between gap-3 rounded-md border bg-muted/40 px-3 py-2.5">
              <div className="flex min-w-0 items-start gap-2">
                <TerminalIcon className="mt-0.5 size-4 shrink-0 text-muted-foreground" />
                <pre className="overflow-x-auto font-mono text-foreground text-xs leading-relaxed">
                  <code>{syncCommand}</code>
                </pre>
              </div>
              <Button
                size="sm"
                variant="outline"
                className="h-7 shrink-0 gap-1.5 px-2.5 text-xs"
                onClick={() => void handleCopy("sync", syncCommand)}
              >
                {copiedCmd === "sync" ? (
                  <CheckIcon className="size-3.5 text-emerald-500" />
                ) : (
                  <CopyIcon className="size-3.5" />
                )}
                {copiedCmd === "sync" ? L("已复制", "Copied") : L("复制命令", "Copy")}
              </Button>
            </div>
          </div>

          <p className="text-muted-foreground text-xs">
            {L(
              "升级会保留原有 PostgreSQL 数据、./data 与 ./skills，并自动生成代理密钥、启用认证最小权限代理及沙箱防火墙隔离。你也可以随时在「系统 → 沙箱容器」页再次查看命令。",
              "Preserves PostgreSQL data, ./data, and ./skills while auto-generating the proxy token, switching to the hardened authenticating proxy, and applying host sandbox firewall rules. You can also view these commands anytime under System → Sandbox.",
            )}
          </p>
        </div>

        <DialogFooter>
          <Button variant="outline" size="sm" asChild onClick={() => handleOpenChange(false)}>
            <Link href="/system/sandbox">{L("前往沙箱管理页", "Open Sandbox Page")}</Link>
          </Button>
          <Button size="sm" onClick={() => handleOpenChange(false)}>
            {L("稍后提醒", "Remind me later")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
