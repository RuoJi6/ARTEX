"use client";

import * as React from "react";

import Link from "next/link";

import {
  BoxIcon,
  CheckIcon,
  CopyIcon,
  ExternalLinkIcon,
  PlayIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SquareIcon,
  TerminalIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { SandboxContainerInfo, SandboxGlobalStatus } from "@/lib/types";

function fmtBytes(n?: number): string {
  if (!n || n <= 0) return "0 B";
  if (n >= 1 << 30) return `${(n / (1 << 30)).toFixed(2)} GiB`;
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MiB`;
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KiB`;
  return `${n} B`;
}

function ownerHref(c: SandboxContainerInfo): string | null {
  if (c.scope === "task" && c.owner_id) {
    return `/function/tasks/detail?id=${encodeURIComponent(c.owner_id)}`;
  }
  if (c.scope === "session" && c.owner_id) {
    const num = c.owner_id.startsWith("conv-") ? c.owner_id.slice(5) : c.owner_id;
    return num ? `/chat?c=${encodeURIComponent(num)}` : "/chat";
  }
  return null;
}

export function SandboxCard() {
  const { isEn } = useLiveTranslation();
  const L = (zh: string, en: string) => (isEn ? en : zh);

  const [status, setStatus] = React.useState<SandboxGlobalStatus | null>(null);
  const [loading, setLoading] = React.useState(false);
  const [saving, setSaving] = React.useState(false);
  const [pruning, setPruning] = React.useState(false);
  const [busyKey, setBusyKey] = React.useState("");
  const [upgradeTag, setUpgradeTag] = React.useState("v0.3.35");
  const [copiedCmd, setCopiedCmd] = React.useState<"" | "git" | "sync">("");
  const [image, setImage] = React.useState("");
  const [memoryMB, setMemoryMB] = React.useState("2048");
  const [cpus, setCpus] = React.useState("2");
  const [pidsLimit, setPidsLimit] = React.useState("256");
  const [shmSizeMB, setShmSizeMB] = React.useState("512");
  const [runtime, setRuntime] = React.useState("");
  const [autoStop, setAutoStop] = React.useState(true);
  const [idleMin, setIdleMin] = React.useState("20");

  const applyStatus = React.useCallback((s: SandboxGlobalStatus) => {
    setStatus(s);
    setImage(s.image || "");
    setMemoryMB(String(s.memory_mb || 2048));
    setCpus(String(s.cpus || 2));
    setPidsLimit(String(s.pids_limit || 256));
    setShmSizeMB(String(s.shm_size_mb || 512));
    setRuntime(s.runtime || "");
    setAutoStop(s.auto_stop_on_complete !== false);
    setIdleMin(String(s.session_idle_minutes || 20));
  }, []);

  const load = React.useCallback(
    async (progressive = false) => {
      setLoading(true);
      try {
        const s = await api.sandboxStatus(!progressive);
        applyStatus(s);
        if (progressive && s.enabled && s.containers.some((c) => c.state === "running")) {
          void api
            .sandboxStatus(true)
            .then(applyStatus)
            .catch(() => {
              // ignore transient background stats hydration errors
            });
        }
      } catch {
        // keep silent on initial load failure in mock/offline environments
      } finally {
        setLoading(false);
      }
    },
    [applyStatus],
  );

  React.useEffect(() => {
    void load(true);
  }, [load]);

  React.useEffect(() => {
    api
      .version()
      .then((v) => {
        const raw = (v.version ?? "").trim().replace(/^v(?=\d)/, "");
        if (/^\d+\.\d+\.\d+$/.test(raw)) {
          setUpgradeTag(`v${raw}`);
        }
      })
      .catch(() => {
        // keep default release tag fallback
      });
  }, []);

  const gitUpgradeCommand = `git pull --ff-only && ./update.sh --upgrade --tag ${upgradeTag} --skip-git-pull`;
  const syncUpgradeCommand = `(set -e; mkdir -p scripts; if [ -f docker-compose.yml ]; then cp docker-compose.yml docker-compose.yml.bak; fi; for f in docker-compose.yml update.sh scripts/deploy-lib.sh scripts/artex-sandbox-firewall.sh; do curl -fsSL "https://raw.githubusercontent.com/RuoJi6/ARTEX/${upgradeTag}/$f" -o "$f"; done; chmod +x update.sh scripts/deploy-lib.sh scripts/artex-sandbox-firewall.sh) && ./update.sh --upgrade --tag ${upgradeTag} --skip-git-pull`;

  const handleCopyUpgradeCommand = async (kind: "git" | "sync", cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
      setCopiedCmd(kind);
      toast.success(L("升级命令已复制", "Upgrade command copied"));
      window.setTimeout(() => setCopiedCmd((prev) => (prev === kind ? "" : prev)), 2000);
    } catch {
      toast.error(L("复制失败，请手动复制命令", "Copy failed, please copy manually"));
    }
  };

  const handleSave = async () => {
    setSaving(true);
    try {
      const updated = await api.updateSandboxSettings({
        image: image.trim(),
        memory_mb: Number(memoryMB) || 2048,
        cpus: Number(cpus) || 2,
        pids_limit: Number(pidsLimit) || 256,
        shm_size_mb: Number(shmSizeMB) || 512,
        runtime: runtime.trim(),
        auto_stop_on_complete: autoStop,
        session_idle_minutes: Number(idleMin) || 20,
      });
      applyStatus(updated);
      toast.success(L("沙箱配置已保存（新创建或重建的容器生效）", "Sandbox settings saved"));
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setSaving(false);
    }
  };

  const handlePrune = async () => {
    setPruning(true);
    try {
      const r = await api.pruneSandboxContainers();
      toast.success(L(`已清理 ${r.removed} 个已停止的沙箱容器`, `Removed ${r.removed} stopped sandbox container(s)`));
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setPruning(false);
    }
  };

  const handleStartOne = async (scope: string, ownerID: string) => {
    const key = `${scope}:${ownerID}`;
    setBusyKey(key);
    try {
      await api.startSandboxContainer(scope, ownerID);
      toast.success(L("容器已启动", "Container started"));
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const handleStopOne = async (scope: string, ownerID: string) => {
    const key = `${scope}:${ownerID}`;
    setBusyKey(key);
    try {
      await api.stopSandboxContainer(scope, ownerID);
      toast.success(L("容器已停止", "Container stopped"));
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const handleRecreateOne = async (c: SandboxContainerInfo) => {
    const key = `${c.scope}:${c.owner_id}`;
    setBusyKey(key);
    try {
      await api.recreateSandboxContainer(c.scope, c.owner_id, { pause_task: Boolean(c.task_running) });
      toast.success(L("容器已重建（工作区文件已保留）", "Container recreated"));
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  const handleRemoveOne = async (scope: string, ownerID: string) => {
    const key = `${scope}:${ownerID}`;
    setBusyKey(key);
    try {
      await api.removeSandboxContainer(scope, ownerID);
      toast.success(L("容器已移除", "Container removed"));
      await load();
    } catch (e) {
      toast.error(e instanceof Error ? e.message : String(e));
    } finally {
      setBusyKey("");
    }
  };

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle className="flex items-center gap-2 text-base">
            <BoxIcon className="size-4" />
            {L("沙箱容器隔离", "Sandbox Container Isolation")}
            <Badge variant={status?.enabled ? "default" : "secondary"}>
              {status?.enabled ? "Docker" : L("本地模式", "Local")}
            </Badge>
          </CardTitle>
          <div className="flex items-center gap-1.5">
            <Button size="sm" variant="outline" asChild>
              <Link href="/system/sandbox" className="gap-1">
                {L("容器管理页", "Manage Containers")}
                <ExternalLinkIcon className="size-3.5" />
              </Link>
            </Button>
            {status?.enabled ? (
              <Button size="sm" variant="outline" disabled={pruning} onClick={() => void handlePrune()}>
                <Trash2Icon className="mr-1 size-3.5" />
                {L("清理闲置容器", "Prune Stopped")}
              </Button>
            ) : null}
            <Button
              size="icon-sm"
              variant="ghost"
              disabled={loading}
              onClick={() => void load()}
              title={L("刷新", "Refresh")}
            >
              <RefreshCwIcon className={`size-4 ${loading ? "animate-spin" : ""}`} />
            </Button>
          </div>
        </div>
        <CardDescription>
          {status?.enabled
            ? L(
                `已启用 Docker 容器隔离（网络：${status.network}，关闭容器间互通）。每个任务和对话在独立非 root 容器内执行命令、脚本与浏览器。`,
                `Docker sandbox isolation is active (network: ${status.network}, ICC disabled). Tasks and chat sessions execute tools in isolated non-root containers.`,
              )
            : L(
                "当前为本地执行模式，请在宿主机执行升级脚本切换至沙箱隔离版。",
                "Running in local mode. Run the host upgrade script to switch to the Docker sandbox edition.",
              )}
        </CardDescription>
      </CardHeader>

      <CardContent className="space-y-4">
        {status?.error ? (
          <div className="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
            {status.error}
          </div>
        ) : null}

        {status && !status.enabled ? (
          <div className="space-y-2.5 rounded-md border border-amber-500/40 bg-amber-500/5 p-3">
            <p className="text-muted-foreground text-xs">
              {L(
                "在宿主机原部署目录执行以下命令升级至沙箱隔离版（保留数据库、./data 与 ./skills，需同步新版 docker-compose.yml）：",
                "Run one of the commands below in your host deployment directory to upgrade to the sandbox edition (preserves DB, ./data, and ./skills; requires latest docker-compose.yml):",
              )}
            </p>
            <div className="space-y-1">
              <p className="font-medium text-foreground text-[11px]">
                {L("Git clone 部署目录", "Git clone deployment")}
              </p>
              <div className="flex items-center justify-between gap-2 rounded border bg-background px-3 py-2">
                <div className="flex min-w-0 items-center gap-2">
                  <TerminalIcon className="size-3.5 shrink-0 text-muted-foreground" />
                  <code className="overflow-x-auto font-mono text-foreground text-xs">{gitUpgradeCommand}</code>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="h-7 shrink-0 gap-1 px-2 text-xs"
                  onClick={() => void handleCopyUpgradeCommand("git", gitUpgradeCommand)}
                >
                  {copiedCmd === "git" ? (
                    <CheckIcon className="size-3.5 text-emerald-500" />
                  ) : (
                    <CopyIcon className="size-3.5" />
                  )}
                  {copiedCmd === "git" ? L("已复制", "Copied") : L("复制", "Copy")}
                </Button>
              </div>
            </div>
            <div className="space-y-1">
              <p className="font-medium text-foreground text-[11px]">
                {L("非 Git 部署目录（自动同步编排与脚本）", "Non-Git deployment (syncs compose & scripts)")}
              </p>
              <div className="flex items-center justify-between gap-2 rounded border bg-background px-3 py-2">
                <div className="flex min-w-0 items-center gap-2">
                  <TerminalIcon className="size-3.5 shrink-0 text-muted-foreground" />
                  <code className="overflow-x-auto font-mono text-foreground text-xs">{syncUpgradeCommand}</code>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  className="h-7 shrink-0 gap-1 px-2 text-xs"
                  onClick={() => void handleCopyUpgradeCommand("sync", syncUpgradeCommand)}
                >
                  {copiedCmd === "sync" ? (
                    <CheckIcon className="size-3.5 text-emerald-500" />
                  ) : (
                    <CopyIcon className="size-3.5" />
                  )}
                  {copiedCmd === "sync" ? L("已复制", "Copied") : L("复制", "Copy")}
                </Button>
              </div>
            </div>
          </div>
        ) : null}

        {status?.enabled ? (
          <>
            <div className="grid grid-cols-1 gap-3 md:grid-cols-3">
              <div className="space-y-1">
                <Label className="text-xs">{L("沙箱工具镜像", "Sandbox Image")}</Label>
                <Input
                  value={image}
                  onChange={(e) => setImage(e.target.value)}
                  placeholder="ruoji6/artex-sandbox:latest"
                />
              </div>
              <div className="space-y-1">
                <Label className="text-xs">{L("单容器内存上限 (MiB)", "Memory Limit (MiB)")}</Label>
                <Input type="number" min={256} value={memoryMB} onChange={(e) => setMemoryMB(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label className="text-xs">{L("单容器 CPU 核数", "CPU Cores")}</Label>
                <Input type="number" step="0.5" min={0.25} value={cpus} onChange={(e) => setCpus(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label className="text-xs">{L("进程数上限 (PIDs)", "PIDs Limit")}</Label>
                <Input type="number" min={32} value={pidsLimit} onChange={(e) => setPidsLimit(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label className="text-xs">{L("共享内存 /dev/shm (MiB)", "Shared Memory (MiB)")}</Label>
                <Input type="number" min={64} value={shmSizeMB} onChange={(e) => setShmSizeMB(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label className="text-xs">
                  {L("容器运行时（留空默认 runc / 可填 runsc）", "Runtime (blank=runc, or runsc)")}
                </Label>
                <Input value={runtime} onChange={(e) => setRuntime(e.target.value)} placeholder="runc / runsc" />
              </div>
            </div>

            <div className="flex flex-wrap items-center justify-between gap-3 rounded-md border bg-muted/30 px-3 py-2.5">
              <div className="flex items-center gap-3">
                <Switch checked={autoStop} onCheckedChange={setAutoStop} />
                <div>
                  <div className="text-xs font-medium">
                    {L("任务结束或暂停后自动停止容器", "Auto-stop container on task finish or pause")}
                  </div>
                  <div className="text-[11px] text-muted-foreground">
                    {L(
                      "释放内存与 CPU，工作区文件保留，恢复任务时自动秒级重启。",
                      "Frees RAM and CPU while keeping workspace files for fast resume.",
                    )}
                  </div>
                </div>
              </div>
              <div className="flex items-center gap-2">
                <Label className="text-xs text-muted-foreground">
                  {L("对话空闲停机(分钟)", "Chat idle stop (min)")}
                </Label>
                <Input
                  className="h-8 w-20"
                  type="number"
                  min={1}
                  value={idleMin}
                  onChange={(e) => setIdleMin(e.target.value)}
                />
                <Button size="sm" disabled={saving} onClick={() => void handleSave()}>
                  {saving ? L("保存中…", "Saving…") : L("保存配置", "Save")}
                </Button>
              </div>
            </div>

            <div className="space-y-2">
              <div className="text-xs font-medium text-muted-foreground">
                {L(`当前托管容器 (${status.containers.length})`, `Managed Containers (${status.containers.length})`)}
              </div>
              {status.containers.length === 0 ? (
                <div className="rounded-md border border-dashed px-3 py-4 text-center text-xs text-muted-foreground">
                  {L(
                    "暂无沙箱容器（任务或对话执行工具时将自动按需创建）",
                    "No sandbox containers yet (created on demand when tasks or chats run tools)",
                  )}
                </div>
              ) : (
                <div className="divide-y rounded-md border">
                  {status.containers.map((c) => {
                    const key = `${c.scope}:${c.owner_id}`;
                    const isBusy = busyKey === key;
                    const href = ownerHref(c);
                    return (
                      <div
                        key={c.container_id || c.name}
                        className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs"
                      >
                        <div className="min-w-0 flex-1 space-y-0.5">
                          <div className="flex items-center gap-2">
                            <Badge variant={c.state === "running" ? "default" : "secondary"}>{c.state}</Badge>
                            {href ? (
                              <Link
                                href={href}
                                className="inline-flex items-center gap-1 font-mono font-medium hover:underline"
                              >
                                {c.scope}:{c.owner_id}
                                <ExternalLinkIcon className="size-3 text-muted-foreground" />
                              </Link>
                            ) : (
                              <span className="font-mono font-medium">
                                {c.scope}:{c.owner_id}
                              </span>
                            )}
                            <span className="font-mono text-[11px] text-muted-foreground">{c.short_id}</span>
                          </div>
                          <div className="truncate font-mono text-[11px] text-muted-foreground">
                            {c.image} · {c.status_text || c.state}
                            {c.state === "running"
                              ? ` · CPU ${(c.cpu_percent ?? 0).toFixed(1)}% · MEM ${fmtBytes(c.mem_usage_bytes)}`
                              : ""}
                            {` · active=${c.active_runs}`}
                          </div>
                        </div>
                        <div className="flex items-center gap-1">
                          {c.state === "running" ? (
                            <Button
                              size="sm"
                              variant="outline"
                              className="h-7 gap-1 text-xs"
                              disabled={isBusy}
                              onClick={() => void handleStopOne(c.scope, c.owner_id)}
                            >
                              <SquareIcon className="size-3" />
                              {L("停止", "Stop")}
                            </Button>
                          ) : (
                            <Button
                              size="sm"
                              variant="default"
                              className="h-7 gap-1 text-xs"
                              disabled={isBusy}
                              onClick={() => void handleStartOne(c.scope, c.owner_id)}
                            >
                              <PlayIcon className="size-3" />
                              {L("启动", "Start")}
                            </Button>
                          )}
                          <Button
                            size="sm"
                            variant="outline"
                            className="h-7 gap-1 text-xs"
                            disabled={isBusy}
                            onClick={() => void handleRecreateOne(c)}
                          >
                            <RotateCcwIcon className="size-3" />
                            {L("重建", "Recreate")}
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            className="h-7 w-7 text-destructive"
                            disabled={isBusy}
                            onClick={() => void handleRemoveOne(c.scope, c.owner_id)}
                            title={L("删除容器", "Remove container")}
                          >
                            <Trash2Icon className="size-3.5" />
                          </Button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          </>
        ) : null}
      </CardContent>
    </Card>
  );
}
