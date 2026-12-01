"use client";

import * as React from "react";

import Link from "next/link";

import {
  ChevronRightIcon,
  DownloadIcon,
  MoreHorizontalIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  SparklesIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react";

import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { useUITranslation } from "@/i18n/use-ui-translation";
import { statusMeta } from "@/lib/status";
import type { Finding, FindingStatus, Severity } from "@/lib/types";
import { cn } from "@/lib/utils";
import { MobileFilterDrawer } from "@/mobile/shell/mobile-filter-drawer";

const SEVERITY_BAR: Record<string, string> = {
  critical: "bg-rose-500",
  high: "bg-red-500",
  medium: "bg-amber-500",
  low: "bg-slate-400",
};

export interface FindingsMobileViewProps {
  view: "cases" | "flat" | "grouped" | "asset";
  onViewChange: (view: "cases" | "flat" | "grouped" | "asset") => void;
  stats: {
    total: number;
    critical: number;
    high: number;
    medium: number;
    low: number;
    vulnclasses: string[];
    tasks?: { id: string | number; name?: string; description?: string; count: number }[];
  };
  search: string;
  onSearchChange: (val: string) => void;
  severity: "all" | Severity;
  onSeverityChange: (val: "all" | Severity) => void;
  status: "all" | FindingStatus;
  onStatusChange: (val: "all" | FindingStatus) => void;
  vulnclass: string;
  onVulnclassChange: (val: string) => void;
  task: string;
  onTaskChange: (val: string) => void;
  sort: "severity" | "time";
  onSortChange: (val: "severity" | "time") => void;
  findingStatuses: readonly FindingStatus[];
  unassignedTaskValue: string;
  dateFilterSlot: React.ReactNode;
  reviewPanelSlot: React.ReactNode;
  flatItems: Finding[];
  flatLoading: boolean;
  flatLoaded: boolean;
  flatPaginationSlot: React.ReactNode;
  casesViewSlot?: React.ReactNode;
  groupedViewSlot?: React.ReactNode;
  assetViewSlot?: React.ReactNode;
  reviewing: boolean;
  canAutoMerge: boolean;
  onAutoMerge: () => void;
  onExport: () => void;
  onCleanup: () => void;
  canCleanup: boolean;
  onStatusItemChange: (finding: Finding, nextStatus: FindingStatus) => void;
}

export function FindingsMobileView(props: FindingsMobileViewProps) {
  const { ui } = useUITranslation();
  const { t } = useLiveTranslation();
  const [filterOpen, setFilterOpen] = React.useState(false);

  const {
    view,
    onViewChange,
    stats,
    search,
    onSearchChange,
    severity,
    onSeverityChange,
    status,
    onStatusChange,
    vulnclass,
    onVulnclassChange,
    task,
    onTaskChange,
    sort,
    onSortChange,
    findingStatuses,
    unassignedTaskValue,
    dateFilterSlot,
    reviewPanelSlot,
    flatItems,
    flatLoading,
    flatLoaded,
    flatPaginationSlot,
    casesViewSlot,
    groupedViewSlot,
    assetViewSlot,
    reviewing,
    canAutoMerge,
    onAutoMerge,
    onExport,
    onCleanup,
    canCleanup,
    onStatusItemChange,
  } = props;

  const activeFilterCount =
    (severity !== "all" ? 1 : 0) +
    (status !== "all" ? 1 : 0) +
    (vulnclass !== "all" ? 1 : 0) +
    (task !== "all" ? 1 : 0);

  return (
    <div className="flex flex-col gap-3 pb-2">
      {/* 1. 顶部视图分段切换 */}
      <Tabs value={view} onValueChange={(v) => onViewChange(v as "cases" | "flat" | "grouped" | "asset")}>
        <TabsList className="grid h-9 w-full grid-cols-4 p-0.5">
          <TabsTrigger value="cases" className="px-1 text-xs">
            {ui("screen.f8524eae6e2203")}
          </TabsTrigger>
          <TabsTrigger value="flat" className="px-1 text-xs">
            {ui("screen.69c04c96fe6017")}
          </TabsTrigger>
          <TabsTrigger value="grouped" className="px-1 text-xs">
            {ui("screen.db5e08278bfd13")}
          </TabsTrigger>
          <TabsTrigger value="asset" className="px-1 text-xs">
            {ui("screen.ee7a3d75fc91e4")}
          </TabsTrigger>
        </TabsList>
      </Tabs>

      {/* 2. 紧凑 5 列严重度统计速览（点击直接按严重度过滤） */}
      <div className="grid grid-cols-5 gap-1.5">
        {(
          [
            { key: "all", label: t("common.all"), count: stats.total, tone: "text-foreground" },
            {
              key: "critical",
              label: t("status.severity.critical"),
              count: stats.critical,
              tone: "text-rose-600 dark:text-rose-400",
            },
            {
              key: "high",
              label: t("status.severity.high"),
              count: stats.high,
              tone: "text-red-500 dark:text-red-400",
            },
            {
              key: "medium",
              label: t("status.severity.medium"),
              count: stats.medium,
              tone: "text-amber-500 dark:text-amber-400",
            },
            {
              key: "low",
              label: t("status.severity.low"),
              count: stats.low,
              tone: "text-slate-500 dark:text-slate-400",
            },
          ] as const
        ).map((item) => {
          const active = severity === item.key;
          return (
            <button
              key={item.key}
              type="button"
              onClick={() => onSeverityChange(item.key)}
              className={cn(
                "flex flex-col items-center justify-center rounded-xl border py-2 text-center transition-colors active:scale-95",
                active ? "border-primary/50 bg-primary/10" : "bg-card",
              )}
            >
              <span className={cn("font-bold text-sm tabular-nums leading-tight", item.tone)}>{item.count}</span>
              <span className="mt-0.5 truncate text-[10px] text-muted-foreground">{item.label}</span>
            </button>
          );
        })}
      </div>

      {/* 3. 搜索 + 筛选抽屉 + 更多工具菜单 */}
      <div className="flex items-center gap-2">
        <div className="relative min-w-0 flex-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            type="search"
            value={search}
            onChange={(e) => onSearchChange(e.target.value)}
            placeholder={ui("screen.3e04372feb7849")}
            className="h-9 pl-8 text-sm"
          />
          {search && (
            <button
              type="button"
              onClick={() => onSearchChange("")}
              className="absolute top-1/2 right-2 -translate-y-1/2 text-muted-foreground"
            >
              <XIcon className="size-4" />
            </button>
          )}
        </div>

        <Button
          type="button"
          size="sm"
          variant={activeFilterCount > 0 ? "default" : "outline"}
          className="h-9 shrink-0 gap-1 px-2.5"
          onClick={() => setFilterOpen(true)}
        >
          <SlidersHorizontalIcon className="size-3.5" aria-hidden="true" />
          <span>{t("mobile.filter")}</span>
          {activeFilterCount > 0 && (
            <span className="inline-flex size-4 items-center justify-center rounded-full bg-background/20 font-semibold text-[10px]">
              {activeFilterCount}
            </span>
          )}
        </Button>

        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <Button
              type="button"
              size="icon"
              variant="outline"
              className="size-9 shrink-0"
              aria-label={t("mobile.findings.actions")}
            >
              <MoreHorizontalIcon className="size-4" aria-hidden="true" />
            </Button>
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end">
            <DropdownMenuItem disabled={!canAutoMerge || reviewing} onClick={onAutoMerge}>
              <SparklesIcon className="size-4" />
              {reviewing ? t("findingsAutoMerge.running") : t("findingsAutoMerge.button")}
            </DropdownMenuItem>
            <DropdownMenuItem onClick={onExport}>
              <DownloadIcon className="size-4" />
              {ui("screen.76420433f22d1c")}
            </DropdownMenuItem>
            <DropdownMenuItem
              disabled={!canCleanup}
              onClick={onCleanup}
              className="text-destructive focus:text-destructive"
            >
              <Trash2Icon className="size-4" />
              {t("findingsCleanup.button")}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </div>

      {reviewPanelSlot}

      {/* 4. 视图内容区：平铺视图采用原生卡片流，其余视图复用原组件并做小屏排布 */}
      {view === "flat" && (
        <div className="flex flex-col gap-2.5">
          {flatLoading && !flatLoaded ? (
            <div className="flex min-h-36 items-center justify-center">
              <Spinner />
            </div>
          ) : flatItems.length === 0 ? (
            <Card className="flex items-center justify-center border-dashed py-14 text-muted-foreground text-sm">
              {t("overview.emptyFindings")}
            </Card>
          ) : (
            flatItems.map((item) => (
              <Card key={item.id} className="relative gap-0 overflow-hidden p-3.5 pl-4">
                <span
                  className={cn("absolute inset-y-0 left-0 w-1", SEVERITY_BAR[item.severity] ?? "bg-slate-400")}
                  aria-hidden="true"
                />

                <div className="flex items-start justify-between gap-2">
                  <Link href={`/function/findings/detail?id=${item.id}`} prefetch={false} className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <StatusBadge
                        domain="severity"
                        value={item.severity}
                        className="shrink-0 px-1.5 py-0 text-[10px]"
                      />
                      <span className="font-mono text-[10px] text-muted-foreground">#{item.id}</span>
                    </div>
                    <div className="mt-1 line-clamp-2 font-semibold text-sm leading-snug">
                      {item.name ? item.name : item.vulnclass}
                    </div>
                  </Link>
                </div>

                {item.summary && (
                  <p className="mt-1.5 line-clamp-2 text-muted-foreground text-xs leading-relaxed">{item.summary}</p>
                )}

                <div className="mt-2.5 flex items-center justify-between gap-2 border-t pt-2.5">
                  <Select value={item.status} onValueChange={(v) => onStatusItemChange(item, v as FindingStatus)}>
                    <SelectTrigger className="h-7 w-auto gap-1.5 border bg-muted/30 px-2 text-xs">
                      <StatusBadge
                        domain="finding"
                        value={item.status}
                        dot
                        className="border-0 bg-transparent p-0 text-[11px]"
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {findingStatuses.map((st) => (
                        <SelectItem key={st} value={st}>
                          {statusMeta("finding", st, t).label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>

                  <Button asChild size="sm" variant="ghost" className="h-7 gap-0.5 px-2 text-xs">
                    <Link href={`/function/findings/detail?id=${item.id}`} prefetch={false}>
                      <span>{t("mobile.findings.viewDetail")}</span>
                      <ChevronRightIcon className="size-3.5" aria-hidden="true" />
                    </Link>
                  </Button>
                </div>
              </Card>
            ))
          )}
          <div className="pt-1">{flatPaginationSlot}</div>
        </div>
      )}

      {view === "cases" && casesViewSlot}
      {view === "grouped" && groupedViewSlot}
      {view === "asset" && assetViewSlot}

      {/* 底部筛选抽屉 */}
      <MobileFilterDrawer
        open={filterOpen}
        onOpenChange={setFilterOpen}
        onReset={() => {
          onSeverityChange("all");
          onStatusChange("all");
          onVulnclassChange("all");
          onTaskChange("all");
        }}
      >
        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{ui("screen.6320b4a8722a85")}</div>
          <Select value={status} onValueChange={(v) => onStatusChange(v as "all" | FindingStatus)}>
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{ui("screen.0a379c1e7398fb")}</SelectItem>
              {findingStatuses.map((st) => (
                <SelectItem key={st} value={st}>
                  {statusMeta("finding", st, t).label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{ui("screen.5600494fad709b")}</div>
          <Select value={vulnclass} onValueChange={onVulnclassChange}>
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{ui("screen.267c4a7a86dd18")}</SelectItem>
              {stats.vulnclasses.map((vc) => (
                <SelectItem key={vc} value={vc}>
                  {vc}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{ui("screen.5253040db8643c")}</div>
          <Select value={task} onValueChange={onTaskChange}>
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{ui("screen.6ff947356394e3")}</SelectItem>
              <SelectItem value={unassignedTaskValue}>{ui("screen.dde6973aeb2ebd")}</SelectItem>
              {(stats.tasks ?? []).map((item) => {
                const id = String(item.id);
                const label = item.name || item.description || ui("screen.7745921f06386f", { v0: id });
                return (
                  <SelectItem key={id} value={id}>
                    {label} ({item.count})
                  </SelectItem>
                );
              })}
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{t("mobile.tasks.sort")}</div>
          <Select value={sort} onValueChange={(v) => onSortChange(v as "severity" | "time")}>
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="severity">{ui("screen.51b3f7e930e994")}</SelectItem>
              <SelectItem value="time">{ui("screen.5f622df4ed5693")}</SelectItem>
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{t("mobile.filter")}</div>
          <div className="w-full">{dateFilterSlot}</div>
        </div>
      </MobileFilterDrawer>
    </div>
  );
}
