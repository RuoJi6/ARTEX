"use client";

import type * as React from "react";

import Link from "next/link";

import type { TFunction } from "i18next";
import {
  ActivityIcon,
  ArrowUpRightIcon,
  BugIcon,
  ChevronRightIcon,
  ClockIcon,
  CpuIcon,
  HardDriveIcon,
  MemoryStickIcon,
  NetworkIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  TargetIcon,
  ZapIcon,
} from "lucide-react";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";

import { StatusBadge } from "@/components/status-badge";
import { Badge } from "@/components/ui/badge";
import { Card } from "@/components/ui/card";
import { type ChartConfig, ChartContainer, ChartTooltip, ChartTooltipContent } from "@/components/ui/chart";
import { Progress } from "@/components/ui/progress";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import type {
  Activity,
  Finding,
  InterceptPending,
  LLMProfile,
  Settings,
  Stats,
  SystemMetrics,
  Task,
  TrafficExchange,
} from "@/lib/types";
import { cn } from "@/lib/utils";

const ASSET_COLORS: Record<string, string> = {
  root_domain: "bg-blue-500",
  ip: "bg-indigo-400",
  subdomain: "bg-violet-500",
  app: "bg-orange-400",
  service: "bg-cyan-500",
  endpoint: "bg-emerald-500",
};

const SEVERITY_BAR: Record<string, string> = {
  critical: "bg-rose-500",
  high: "bg-red-500",
  medium: "bg-amber-500",
  low: "bg-slate-400",
};

function fmtRel(ts: string | number | undefined, translate: TFunction): string {
  if (!ts) return "—";
  const ms = Date.now() - (typeof ts === "number" ? ts * 1000 : Date.parse(ts));
  const s = Math.floor(ms / 1000);
  if (s < 60) return translate("overview.secondsAgo", { count: s });
  const m = Math.floor(s / 60);
  if (m < 60) return translate("overview.minutesAgo", { count: m });
  const h = Math.floor(m / 60);
  if (h < 24) return translate("overview.hoursAgo", { count: h });
  return translate("overview.daysAgo", { count: Math.floor(h / 24) });
}

function fmtTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1000) return `${(n / 1000).toFixed(1)}k`;
  return String(n);
}

function statusColor(code: number): string {
  if (code < 300) return "text-emerald-500";
  if (code < 400) return "text-blue-400";
  if (code < 500) return "text-amber-400";
  return "text-red-400";
}

function statusBg(code: number): string {
  if (code < 300) return "bg-emerald-500";
  if (code < 400) return "bg-blue-400";
  if (code < 500) return "bg-amber-400";
  return "bg-red-400";
}

function kindLabel(a: Activity): string {
  if (a.kind === "tool_use") return a.tool ?? "tool_use";
  if (a.kind === "tool_result") return "tool_result";
  return a.kind;
}

function workerBg(w: string): string {
  if (w === "planner") return "border-violet-500/20 bg-violet-500/10 text-violet-400";
  if (w === "mainagent") return "border-cyan-500/20 bg-cyan-500/10 text-cyan-400";
  return "border-blue-500/20 bg-blue-500/10 text-blue-400";
}

export interface DashboardTokenBucket {
  input: number;
  output: number;
  cacheRead: number;
  cacheWrite: number;
  taskCount: number;
}

export interface DashboardMobileProps {
  stats: Stats | null;
  settings: Settings | null;
  systemMetrics: SystemMetrics | null;
  tasks: Task[];
  findings: Finding[];
  activity: Activity[];
  traffic: TrafficExchange[];
  pending: InterceptPending[];
  llmProfiles: LLMProfile[];
  activeProfile: LLMProfile | undefined;
  tasksByStatus: Record<string, number>;
  findingsBySev: { critical: number; high: number; medium: number; low: number };
  sortedTasks: Task[];
  recentFindings: Finding[];
  recentActivity: Activity[];
  totalAssets: number;
  assetByType: [string, number][];
  assetMax: number;
  assetTypeLabels: Record<string, string>;
  trafficByCodes: { code: number; n: number }[];
  trafficMax: number;
  recentTraffic: TrafficExchange[];
  tokenVersion: "old" | "new";
  setTokenVersion: React.Dispatch<React.SetStateAction<"old" | "new">>;
  tokenTab: number | null | "all";
  setTokenTab: React.Dispatch<React.SetStateAction<number | null | "all">>;
  tokenDays: 7 | 30 | 90 | 180 | 365;
  setTokenDays: React.Dispatch<React.SetStateAction<7 | 30 | 90 | 180 | 365>>;
  tokenByProfile: Map<number | null, DashboardTokenBucket>;
  defaultProfileId: number | null;
  displayedTokens: DashboardTokenBucket;
  dailyTokenData: { date: string; input: number; output: number; cacheRead: number }[];
  dailyTrendConfig: ChartConfig;
}

function SectionHeader({
  icon: Icon,
  title,
  action,
}: {
  readonly icon: React.ElementType;
  readonly title: string;
  readonly action?: React.ReactNode;
}) {
  return (
    <div className="mb-3 flex items-center justify-between gap-2">
      <div className="flex min-w-0 items-center gap-1.5 font-semibold text-[13px]">
        <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
        <span className="truncate">{title}</span>
      </div>
      {action}
    </div>
  );
}

export function DashboardMobileView(props: DashboardMobileProps) {
  const { t: translate } = useLiveTranslation();
  const {
    stats,
    settings,
    systemMetrics,
    tasks,
    findings,
    activity,
    traffic,
    pending,
    llmProfiles,
    activeProfile,
    tasksByStatus,
    findingsBySev,
    sortedTasks,
    recentFindings,
    recentActivity,
    totalAssets,
    assetByType,
    assetMax,
    assetTypeLabels,
    trafficByCodes,
    trafficMax,
    recentTraffic,
    tokenVersion,
    setTokenVersion,
    tokenTab,
    setTokenTab,
    tokenDays,
    setTokenDays,
    tokenByProfile,
    defaultProfileId,
    displayedTokens,
    dailyTokenData,
    dailyTrendConfig,
  } = props;

  const totalTokenCount = displayedTokens.input + displayedTokens.output;
  const cacheHitPct =
    displayedTokens.input > 0 ? Math.round((displayedTokens.cacheRead / displayedTokens.input) * 100) : 0;

  return (
    <div className="flex flex-col gap-3.5 pb-2">
      {/* 1. 待审批醒目提示（有待审批时置顶） */}
      {pending.length > 0 && (
        <Link
          href="/system/intercept/approvals"
          prefetch={false}
          className="flex items-center gap-3 rounded-xl border border-amber-500/30 bg-amber-500/10 px-3.5 py-3 transition-colors active:scale-[0.99]"
        >
          <div className="flex size-9 shrink-0 items-center justify-center rounded-lg bg-amber-500/20 text-amber-600 dark:text-amber-400">
            <ShieldAlertIcon className="size-4.5" aria-hidden="true" />
          </div>
          <div className="min-w-0 flex-1">
            <div className="font-semibold text-amber-700 text-xs dark:text-amber-300">
              {translate("overview.pendingApprovals", { count: pending.length })}
            </div>
            <div className="mt-0.5 truncate text-[11px] text-amber-700/80 dark:text-amber-200/80">
              {pending[0]?.tool_name} · {pending[0]?.agent_name}
            </div>
          </div>
          <ChevronRightIcon className="size-4 shrink-0 text-amber-600 dark:text-amber-400" aria-hidden="true" />
        </Link>
      )}

      {/* 2. 容器系统资源（3 等分紧凑条） */}
      {systemMetrics && (
        <Card className="p-3">
          {!systemMetrics.supported ? (
            <div className="text-muted-foreground text-xs" role="status">
              {translate("overview.resourceUnsupported")}
            </div>
          ) : (
            <div className="space-y-2" role="status" aria-live="polite">
              <div className="font-medium text-[11px] text-muted-foreground">
                {translate("overview.containerResources")}
              </div>
              <div className="grid grid-cols-3 gap-2.5">
                {(
                  [
                    [CpuIcon, "CPU", systemMetrics.cpu.percent],
                    [MemoryStickIcon, translate("overview.memory"), systemMetrics.memory.percent],
                    [HardDriveIcon, translate("overview.disk"), systemMetrics.data_disk.percent],
                  ] as const
                ).map(([Icon, label, value]) => (
                  <div key={label} className="min-w-0 rounded-lg bg-muted/40 px-2.5 py-2">
                    <div className="mb-1 flex items-center justify-between gap-1 text-[10px]">
                      <span className="inline-flex min-w-0 items-center gap-1 text-muted-foreground">
                        <Icon className="size-3 shrink-0" aria-hidden="true" />
                        <span className="truncate">{label}</span>
                      </span>
                      <span className="shrink-0 font-mono font-semibold text-foreground tabular-nums">
                        {Math.round(value)}%
                      </span>
                    </div>
                    <Progress value={Math.min(100, Math.max(0, value))} className="h-1" />
                  </div>
                ))}
              </div>
            </div>
          )}
        </Card>
      )}

      {/* 3. 核心 KPI：2×2 + 1 全宽卡 */}
      <div className="grid grid-cols-2 gap-2.5">
        <Link href="/function/tasks" prefetch={false} className="block">
          <Card className="h-full gap-1.5 p-3.5 transition-colors active:bg-accent/50">
            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <TargetIcon className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{translate("overview.activeTasks")}</span>
            </div>
            <div className="flex items-baseline gap-1">
              <span className="font-bold text-2xl tabular-nums">{tasksByStatus.running ?? 0}</span>
              <span className="text-muted-foreground text-xs">/ {tasks.length}</span>
            </div>
            <div className="flex flex-wrap gap-x-2 gap-y-0.5 text-[10px]">
              {(tasksByStatus.running ?? 0) > 0 && (
                <span className="text-blue-500 dark:text-blue-400">
                  {translate("overview.exploring")} {tasksByStatus.running}
                </span>
              )}
              {(tasksByStatus.paused ?? 0) > 0 && (
                <span className="text-amber-500 dark:text-amber-400">
                  {translate("overview.paused")} {tasksByStatus.paused}
                </span>
              )}
              {(tasksByStatus.done ?? 0) > 0 && (
                <span className="text-emerald-600 dark:text-emerald-400">
                  {translate("overview.done")} {tasksByStatus.done}
                </span>
              )}
              {tasks.length === 0 && <span className="text-muted-foreground">{translate("overview.emptyTasks")}</span>}
            </div>
          </Card>
        </Link>

        <Link href="/function/findings" prefetch={false} className="block">
          <Card className="h-full gap-1.5 p-3.5 transition-colors active:bg-accent/50">
            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <BugIcon className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{translate("overview.confirmedFindings")}</span>
            </div>
            <div className="font-bold text-2xl tabular-nums">{findings.length}</div>
            <div className="flex flex-wrap gap-x-2 gap-y-0.5 text-[10px]">
              <span className="text-rose-500">
                {translate("overview.critical")} {findingsBySev.critical}
              </span>
              <span className="text-red-500 dark:text-red-400">
                {translate("overview.high")} {findingsBySev.high}
              </span>
              <span className="text-amber-500 dark:text-amber-400">
                {translate("overview.medium")} {findingsBySev.medium}
              </span>
            </div>
          </Card>
        </Link>

        <Link href="/function/assets" prefetch={false} className="block">
          <Card className="h-full gap-1.5 p-3.5 transition-colors active:bg-accent/50">
            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <NetworkIcon className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{translate("overview.assetNodes")}</span>
            </div>
            <div className="font-bold text-2xl tabular-nums">{totalAssets}</div>
            <div className="truncate text-[10px] text-muted-foreground">{translate("overview.sharedAcrossTasks")}</div>
          </Card>
        </Link>

        <Link href="/function/traffic" prefetch={false} className="block">
          <Card className="h-full gap-1.5 p-3.5 transition-colors active:bg-accent/50">
            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <ActivityIcon className="size-3.5 shrink-0" aria-hidden="true" />
              <span className="truncate">{translate("overview.trafficExchanges")}</span>
            </div>
            <div className="font-bold text-2xl tabular-nums">{traffic.length}</div>
            <div className="flex items-center gap-1.5 text-[10px] text-muted-foreground">
              {settings?.traffic_capture ? (
                <>
                  <span className="inline-block size-1.5 rounded-full bg-emerald-500" />
                  <span className="truncate">{translate("overview.recording")}</span>
                </>
              ) : (
                <span className="truncate">{translate("overview.captureDisabled")}</span>
              )}
            </div>
          </Card>
        </Link>

        <Card className="col-span-2 gap-1 p-3.5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-1.5 text-[11px] text-muted-foreground">
              <ZapIcon className="size-3.5 shrink-0" aria-hidden="true" />
              {translate("overview.tokenUsage")}
            </div>
            <span className="font-mono font-semibold text-base tabular-nums">{fmtTokens(totalTokenCount) || "—"}</span>
          </div>
          <div className="text-[11px] text-muted-foreground tabular-nums">
            {translate("overview.tokenBreakdown", {
              input: fmtTokens(displayedTokens.input),
              cache: fmtTokens(displayedTokens.cacheRead),
              output: fmtTokens(displayedTokens.output),
            })}
          </div>
        </Card>
      </div>

      {/* 4. 近期任务卡片流（取代 6 列裸表格） */}
      <Card className="p-3.5">
        <SectionHeader
          icon={ClockIcon}
          title={translate("overview.tasks")}
          action={
            <Link
              href="/function/tasks"
              prefetch={false}
              className="inline-flex items-center gap-0.5 text-muted-foreground text-xs hover:text-foreground"
            >
              {translate("overview.all")}
              <ArrowUpRightIcon className="size-3.5" aria-hidden="true" />
            </Link>
          }
        />

        {sortedTasks.length === 0 ? (
          <div className="py-5 text-center text-muted-foreground text-xs">{translate("overview.emptyTasks")}</div>
        ) : (
          <div className="space-y-2">
            {sortedTasks.map((task) => {
              const goalsPct = task.goals_total ? Math.round(((task.goals_met ?? 0) / task.goals_total) * 100) : null;
              return (
                <Link
                  key={task.id}
                  href={`/function/tasks/detail?id=${task.id}`}
                  prefetch={false}
                  className="block rounded-xl border bg-muted/20 p-3 transition-colors active:bg-accent/50"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="min-w-0 flex-1">
                      <div className="truncate font-medium text-sm">{task.name || task.description}</div>
                      <div className="mt-0.5 truncate font-mono text-[10px] text-muted-foreground">{task.id}</div>
                    </div>
                    <StatusBadge
                      domain="task"
                      value={task.status}
                      stopReason={task.stop_reason}
                      dot
                      className="shrink-0 px-1.5 py-0 text-[10px]"
                    />
                  </div>
                  <div className="mt-2 flex items-center justify-between gap-3 text-[11px] text-muted-foreground">
                    {goalsPct !== null ? (
                      <div className="flex min-w-0 flex-1 items-center gap-2">
                        <Progress value={goalsPct} className="h-1.5 max-w-28 flex-1" />
                        <span className="shrink-0 tabular-nums">
                          {task.goals_met ?? 0}/{task.goals_total}
                        </span>
                      </div>
                    ) : (
                      <StatusBadge
                        domain="engine"
                        value={task.engine_mode ?? "idle"}
                        className="px-1.5 py-0 text-[10px]"
                      />
                    )}
                    <span className="shrink-0 tabular-nums">
                      {fmtRel(task.last_activity_unix ?? task.created_unix, translate)}
                    </span>
                  </div>
                </Link>
              );
            })}
          </div>
        )}
      </Card>

      {/* 5. LLM Token 消耗趋势 */}
      <Card className="p-3.5">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-1.5 font-semibold text-[13px]">
            <ZapIcon className="size-4 text-muted-foreground" aria-hidden="true" />
            {translate("overview.llmTokens")}
          </div>
          <div className="flex gap-0.5 rounded-md border bg-muted/30 p-0.5">
            {(
              [
                { v: "old", label: translate("overview.legacyMetrics") },
                { v: "new", label: translate("overview.ledgerMetrics") },
              ] as const
            ).map(({ v, label }) => (
              <button
                type="button"
                key={v}
                onClick={() => setTokenVersion(v)}
                className={cn(
                  "rounded px-2 py-0.5 font-medium text-[10px] transition-colors",
                  tokenVersion === v ? "bg-background text-foreground shadow-sm" : "text-muted-foreground",
                )}
              >
                {label}
              </button>
            ))}
          </div>
        </div>

        {/* Profile 横向滑动胶囊 */}
        <div className="no-scrollbar -mx-1 mb-3 flex items-center gap-1.5 overflow-x-auto px-1 pb-0.5">
          <button
            type="button"
            onClick={() => setTokenTab("all")}
            className={cn(
              "shrink-0 rounded-full px-2.5 py-1 font-medium text-[11px] transition-colors",
              tokenTab === "all" ? "bg-foreground text-background" : "bg-muted/50 text-muted-foreground",
            )}
          >
            {translate("overview.all")}
          </button>
          {llmProfiles.map((p) => {
            const key = Number(p.id);
            const hasData = tokenByProfile.has(key) || (p.is_default && tokenByProfile.has(defaultProfileId));
            const resolvedKey = tokenByProfile.has(key) ? key : p.is_default ? defaultProfileId : key;
            return (
              <button
                type="button"
                key={p.id}
                onClick={() => setTokenTab(resolvedKey)}
                className={cn(
                  "flex shrink-0 items-center gap-1 rounded-full px-2.5 py-1 font-medium text-[11px] transition-colors",
                  tokenTab === resolvedKey ? "bg-foreground text-background" : "bg-muted/50 text-muted-foreground",
                  !hasData && "opacity-45",
                )}
              >
                <span>{p.name}</span>
              </button>
            );
          })}
        </div>

        {/* 紧凑 3 列指标 + 缓存命中率 */}
        <div className="mb-3 grid grid-cols-3 gap-2">
          <div className="rounded-lg bg-muted/30 p-2">
            <div className="truncate text-[10px] text-muted-foreground">{translate("overview.uncachedInput")}</div>
            <div className="mt-0.5 font-mono font-semibold text-blue-500 text-xs tabular-nums dark:text-blue-400">
              {fmtTokens(Math.max(0, displayedTokens.input - displayedTokens.cacheRead))}
            </div>
          </div>
          <div className="rounded-lg bg-muted/30 p-2">
            <div className="truncate text-[10px] text-muted-foreground">{translate("overview.cacheHit")}</div>
            <div className="mt-0.5 font-mono font-semibold text-emerald-600 text-xs tabular-nums dark:text-emerald-400">
              {fmtTokens(displayedTokens.cacheRead)} ({cacheHitPct}%)
            </div>
          </div>
          <div className="rounded-lg bg-muted/30 p-2">
            <div className="truncate text-[10px] text-muted-foreground">{translate("overview.output")}</div>
            <div className="mt-0.5 font-mono font-semibold text-violet-600 text-xs tabular-nums dark:text-violet-400">
              {fmtTokens(displayedTokens.output)}
            </div>
          </div>
        </div>

        {/* 日期范围切换 */}
        <div className="no-scrollbar mb-2.5 flex items-center justify-between gap-2 overflow-x-auto">
          <div className="flex shrink-0 gap-2.5 text-[10px] text-muted-foreground">
            {(["input", "output", "cacheRead"] as const).map((k) => (
              <span key={k} className="flex items-center gap-1">
                <span className="inline-block size-2 rounded-sm" style={{ background: dailyTrendConfig[k].color }} />
                {dailyTrendConfig[k].label}
              </span>
            ))}
          </div>
        </div>
        <div className="mb-3 grid grid-cols-5 gap-1 rounded-lg border bg-muted/30 p-0.5">
          {(
            [
              { days: 7, label: translate("overview.sevenDays") },
              { days: 30, label: translate("overview.thirtyDays") },
              { days: 90, label: translate("overview.threeMonths") },
              { days: 180, label: translate("overview.sixMonths") },
              { days: 365, label: translate("overview.oneYear") },
            ] as const
          ).map(({ days, label }) => (
            <button
              type="button"
              key={days}
              onClick={() => setTokenDays(days)}
              className={cn(
                "rounded-md py-1 font-medium text-[10px] transition-colors",
                tokenDays === days ? "bg-background text-foreground shadow-sm" : "text-muted-foreground",
              )}
            >
              {label}
            </button>
          ))}
        </div>

        {dailyTokenData.length === 0 ? (
          <div className="flex h-40 items-center justify-center rounded-lg border bg-muted/10 text-muted-foreground text-xs">
            {translate("overview.noData")}
          </div>
        ) : (
          <ChartContainer config={dailyTrendConfig} className="h-[180px] w-full">
            <BarChart data={dailyTokenData} margin={{ top: 4, right: 4, bottom: 0, left: -12 }} maxBarSize={28}>
              <CartesianGrid vertical={false} />
              <XAxis
                dataKey="date"
                tickLine={false}
                axisLine={false}
                tick={{ fontSize: 10 }}
                tickMargin={6}
                interval="preserveStartEnd"
              />
              <YAxis
                tickFormatter={(v) => fmtTokens(Number(v))}
                tickLine={false}
                axisLine={false}
                tick={{ fontSize: 10 }}
                width={42}
              />
              <ChartTooltip
                cursor={false}
                content={
                  <ChartTooltipContent
                    indicator="line"
                    formatter={(value, name) => (
                      <div className="flex w-full items-center justify-between gap-4">
                        <span>
                          {(dailyTrendConfig as Record<string, { label: string }>)[String(name)]?.label ?? String(name)}
                        </span>
                        <span className="font-mono font-semibold tabular-nums">{fmtTokens(Number(value))}</span>
                      </div>
                    )}
                  />
                }
              />
              <Bar dataKey="input" stackId="1" fill="var(--color-input)" radius={[0, 0, 0, 0]} />
              <Bar dataKey="output" stackId="1" fill="var(--color-output)" radius={[0, 0, 0, 0]} />
              <Bar dataKey="cacheRead" stackId="1" fill="var(--color-cacheRead)" radius={[4, 4, 0, 0]} />
            </BarChart>
          </ChartContainer>
        )}
      </Card>

      {/* 6. 最新发现卡片流 */}
      <Card className="p-3.5">
        <SectionHeader
          icon={BugIcon}
          title={translate("overview.findings")}
          action={
            <Link
              href="/function/findings"
              prefetch={false}
              className="inline-flex items-center gap-0.5 text-muted-foreground text-xs hover:text-foreground"
            >
              {translate("overview.all")}
              <ArrowUpRightIcon className="size-3.5" aria-hidden="true" />
            </Link>
          }
        />

        {recentFindings.length === 0 ? (
          <div className="py-5 text-center text-muted-foreground text-xs">{translate("overview.emptyFindings")}</div>
        ) : (
          <div className="space-y-2">
            {recentFindings.slice(0, 6).map((f) => (
              <Link
                key={f.id}
                href={`/function/findings/detail?id=${f.id}`}
                prefetch={false}
                className="relative flex items-start gap-2.5 overflow-hidden rounded-xl border bg-muted/20 p-3 pl-3.5 transition-colors active:bg-accent/50"
              >
                <span
                  className={cn("absolute inset-y-0 left-0 w-1", SEVERITY_BAR[f.severity] ?? "bg-slate-400")}
                  aria-hidden="true"
                />
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-1.5">
                    <StatusBadge domain="severity" value={f.severity} className="shrink-0 px-1.5 py-0 text-[10px]" />
                    <span className="truncate font-semibold text-xs">{f.name || f.vulnclass}</span>
                  </div>
                  <p className="mt-1 line-clamp-2 text-[11px] text-muted-foreground leading-snug">{f.summary}</p>
                </div>
                <span className="shrink-0 text-[10px] text-muted-foreground tabular-nums">
                  {fmtRel(f.ts, translate)}
                </span>
              </Link>
            ))}
          </div>
        )}
      </Card>

      {/* 7. 实时活动流 */}
      <Card className="p-3.5">
        <SectionHeader
          icon={ActivityIcon}
          title={translate("overview.activity")}
          action={
            <span className="text-[11px] text-muted-foreground tabular-nums">
              {translate("overview.eventCount", { count: activity.filter((a) => a.kind !== "usage").length })}
            </span>
          }
        />
        {recentActivity.length === 0 ? (
          <div className="py-5 text-center text-muted-foreground text-xs">{translate("overview.emptyActivity")}</div>
        ) : (
          <div className="divide-y">
            {recentActivity.map((a) => (
              <div key={a.seq} className="space-y-1 py-2.5 first:pt-0 last:pb-0">
                <div className="flex items-center justify-between gap-2">
                  <div className="flex min-w-0 items-center gap-1.5">
                    <span
                      className={cn("shrink-0 rounded border px-1.5 py-0.5 font-mono text-[9px]", workerBg(a.worker))}
                    >
                      {a.worker}
                    </span>
                    <span className="truncate font-medium text-xs">{kindLabel(a)}</span>
                  </div>
                  <span className="shrink-0 text-[10px] text-muted-foreground tabular-nums">
                    {fmtRel(a.ts, translate)}
                  </span>
                </div>
                {a.summary && <p className="line-clamp-2 text-[11px] text-muted-foreground">{a.summary}</p>}
              </div>
            ))}
          </div>
        )}
      </Card>

      {/* 8. 资产分布 & 流量状态码 & 系统状态 */}
      <Card className="p-3.5">
        <SectionHeader
          icon={NetworkIcon}
          title={translate("overview.assetDistribution")}
          action={
            <span className="text-[11px] text-muted-foreground tabular-nums">
              {translate("overview.nodeTotal", { count: totalAssets })}
            </span>
          }
        />
        {assetByType.length === 0 ? (
          <div className="py-4 text-center text-muted-foreground text-xs">{translate("overview.emptyAssets")}</div>
        ) : (
          <div className="space-y-2">
            {assetByType.map(([type, count]) => (
              <div key={type} className="flex items-center gap-2 text-xs">
                <span className="w-12 shrink-0 truncate text-right text-[11px] text-muted-foreground">
                  {assetTypeLabels[type] ?? type}
                </span>
                <div className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted">
                  <div
                    className={cn("h-full rounded-full", ASSET_COLORS[type] ?? "bg-slate-400")}
                    style={{ width: `${(count / assetMax) * 100}%` }}
                  />
                </div>
                <span className="w-7 text-right font-mono text-[11px] tabular-nums">{count}</span>
              </div>
            ))}
          </div>
        )}
      </Card>

      <Card className="p-3.5">
        <SectionHeader
          icon={ActivityIcon}
          title={translate("overview.trafficStatusCodes")}
          action={
            <span className="text-[11px] text-muted-foreground tabular-nums">
              {translate("overview.requestCount", { count: traffic.length })}
            </span>
          }
        />
        {trafficByCodes.length === 0 ? (
          <div className="py-4 text-center text-muted-foreground text-xs">{translate("overview.emptyTraffic")}</div>
        ) : (
          <>
            <div className="mb-3 flex items-end gap-2" style={{ height: 52 }}>
              {trafficByCodes.map(({ code, n }) => (
                <div key={code} className="flex flex-1 flex-col items-center gap-1">
                  <span className="text-[10px] text-muted-foreground tabular-nums">{n}</span>
                  <div
                    className={cn("min-h-1 w-full rounded-sm opacity-80", statusBg(code))}
                    style={{ height: Math.max(4, (n / trafficMax) * 36) }}
                  />
                  <span className={cn("font-mono text-[10px]", statusColor(code))}>{code}</span>
                </div>
              ))}
            </div>
            <div className="space-y-1.5 border-t pt-2.5">
              {recentTraffic.slice(0, 4).map((e) => (
                <div key={e.id} className="flex items-center gap-1.5 text-[11px]">
                  <span
                    className={cn(
                      "shrink-0 rounded border px-1 py-0 font-mono text-[9px]",
                      e.method === "GET"
                        ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-500 dark:text-emerald-400"
                        : "border-blue-500/30 bg-blue-500/10 text-blue-500 dark:text-blue-400",
                    )}
                  >
                    {e.method}
                  </span>
                  <span className="min-w-0 flex-1 truncate font-mono text-muted-foreground">
                    {e.host}
                    {e.url.replace(/^https?:\/\/[^/]+/, "").substring(0, 28)}
                  </span>
                  <span className={cn("shrink-0 font-mono text-[10px]", statusColor(e.status))}>{e.status}</span>
                </div>
              ))}
            </div>
          </>
        )}
      </Card>

      <Card className="p-3.5">
        <SectionHeader icon={ShieldCheckIcon} title={translate("overview.systemStatus")} />
        <div className="space-y-2 text-xs">
          <div className="flex items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2">
            <span className="text-muted-foreground">{translate("overview.llmProfiles")}</span>
            <Badge
              variant="outline"
              className={cn(
                "text-[10px]",
                stats?.llm_configured
                  ? "border-emerald-500/30 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400"
                  : "border-red-500/30 bg-red-500/10 text-red-500 dark:text-red-400",
              )}
            >
              {stats?.llm_configured ? translate("overview.configured") : translate("overview.notConfigured")}
            </Badge>
          </div>
          <div className="flex items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2">
            <span className="text-muted-foreground">{translate("overview.trafficCapture")}</span>
            <Badge
              variant="outline"
              className={cn(
                "text-[10px]",
                settings?.traffic_capture
                  ? "border-violet-500/30 bg-violet-500/10 text-violet-600 dark:text-violet-400"
                  : "text-muted-foreground",
              )}
            >
              {settings?.traffic_capture ? translate("overview.enabled") : translate("overview.disabled")}
            </Badge>
          </div>
          {activeProfile && (
            <div className="flex items-center justify-between gap-2 rounded-lg border bg-muted/20 px-3 py-2">
              <span className="shrink-0 text-muted-foreground">{translate("overview.activeModel")}</span>
              <span className="min-w-0 truncate font-mono text-[11px]">{activeProfile.model}</span>
            </div>
          )}
        </div>
      </Card>
    </div>
  );
}
