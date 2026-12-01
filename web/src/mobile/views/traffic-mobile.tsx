"use client";

import * as React from "react";

import {
  ChevronLeftIcon,
  ChevronRightIcon,
  EraserIcon,
  RadioTowerIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useUITranslation } from "@/i18n/use-ui-translation";
import type { TrafficExchange } from "@/lib/types";
import { cn } from "@/lib/utils";
import { MobileFilterDrawer } from "@/mobile/shell/mobile-filter-drawer";

function fmtBytes(n: number | undefined): string {
  if (!n) return "0 B";
  if (n >= 1 << 20) return `${(n / (1 << 20)).toFixed(1)} MB`;
  if (n >= 1 << 10) return `${(n / (1 << 10)).toFixed(1)} KB`;
  return `${n} B`;
}

function fmtShortTime(ts: string): string {
  const d = new Date(ts);
  if (Number.isNaN(d.getTime())) return ts;
  const pad = (v: number) => String(v).padStart(2, "0");
  return `${pad(d.getMonth() + 1)}/${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
}

function methodBadgeClass(method: string): string {
  switch (method.toUpperCase()) {
    case "GET":
      return "border-emerald-500/30 bg-emerald-500/15 text-emerald-700 dark:text-emerald-400";
    case "POST":
      return "border-blue-500/30 bg-blue-500/15 text-blue-700 dark:text-blue-400";
    case "PUT":
    case "PATCH":
      return "border-amber-500/30 bg-amber-500/15 text-amber-700 dark:text-amber-400";
    case "DELETE":
      return "border-red-500/30 bg-red-500/15 text-red-700 dark:text-red-400";
    default:
      return "border-border bg-muted text-foreground";
  }
}

function statusClass(code: number): string {
  if (code >= 500) return "text-red-600 dark:text-red-400";
  if (code >= 400) return "text-amber-600 dark:text-amber-400";
  if (code >= 300) return "text-blue-600 dark:text-blue-400";
  if (code >= 200) return "text-emerald-600 dark:text-emerald-400";
  return "text-muted-foreground";
}

export interface TrafficMobileViewProps {
  taskScoped: boolean;
  enabled: boolean;
  proxy?: string;
  totalCount: number;
  exchanges: TrafficExchange[];
  loading: boolean;
  query: string;
  onQueryChange: (val: string) => void;
  host: string;
  onHostChange: (val: string) => void;
  method: string;
  onMethodChange: (val: string) => void;
  methods: readonly string[];
  body: string;
  onBodyChange: (val: string) => void;
  path: string;
  onPathChange: (val: string) => void;
  statusFilter: string;
  onStatusFilterChange: (val: string) => void;
  statusBuckets: readonly string[];
  respMin: string;
  onRespMinChange: (val: string) => void;
  respMax: string;
  onRespMaxChange: (val: string) => void;
  size: number;
  onSizeChange: (size: number) => void;
  pageSizes: readonly number[];
  page: number;
  pageCount: number;
  rangeStart: number;
  rangeEnd: number;
  total: number;
  onPageChange: (next: number) => void;
  selectedFlows: Map<string, TrafficExchange>;
  onToggleFlow: (flow: TrafficExchange, checked: boolean) => void;
  onClearSelectedFlows: () => void;
  onSelectDetail: (flow: TrafficExchange) => void;
  onOpenLinking: () => void;
  onOpenRepeater: () => void;
  importing: boolean;
  hostPickerSlot?: React.ReactNode;
  canDeleteHost: boolean;
  onDeleteHost: () => void;
  canDeleteAll: boolean;
  onDeleteAll: () => void;
  deleting: boolean;
  onResetFilters: () => void;
}

export function TrafficMobileView(props: TrafficMobileViewProps) {
  const { ui } = useUITranslation();
  const { t } = useTranslation();
  const [filterOpen, setFilterOpen] = React.useState(false);

  const {
    taskScoped,
    enabled,
    proxy,
    totalCount,
    exchanges,
    loading,
    query,
    onQueryChange,
    host,
    onHostChange,
    method,
    onMethodChange,
    methods,
    body,
    onBodyChange,
    path,
    onPathChange,
    statusFilter,
    onStatusFilterChange,
    statusBuckets,
    respMin,
    onRespMinChange,
    respMax,
    onRespMaxChange,
    size,
    onSizeChange,
    pageSizes,
    page,
    pageCount,
    rangeStart,
    rangeEnd,
    total,
    onPageChange,
    selectedFlows,
    onToggleFlow,
    onClearSelectedFlows,
    onSelectDetail,
    onOpenLinking,
    onOpenRepeater,
    importing,
    hostPickerSlot,
    canDeleteHost,
    onDeleteHost,
    canDeleteAll,
    onDeleteAll,
    deleting,
    onResetFilters,
  } = props;

  const activeFilterCount =
    (host.trim() ? 1 : 0) +
    (method !== "all" ? 1 : 0) +
    (body.trim() ? 1 : 0) +
    (path.trim() ? 1 : 0) +
    (statusFilter !== "all" ? 1 : 0) +
    (respMin.trim() || respMax.trim() ? 1 : 0);

  return (
    <div className="flex flex-col gap-3 pb-2">
      {/* 1. 紧凑状态条 */}
      <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border bg-card px-3 py-2 text-xs">
        <div className="flex items-center gap-2">
          <span
            className={cn(
              "inline-flex items-center gap-1 rounded-md border px-2 py-0.5 font-medium text-[11px]",
              enabled
                ? "border-emerald-500/20 bg-emerald-500/15 text-emerald-600 dark:text-emerald-400"
                : "border-transparent bg-muted text-muted-foreground",
            )}
          >
            <RadioTowerIcon className="size-3" aria-hidden="true" />
            {enabled ? ui("screen.2224a30ee2cdf9") : ui("screen.a8c3698b5b8c48")}
          </span>
          {proxy && <span className="font-mono text-[11px] text-muted-foreground">{proxy}</span>}
        </div>
        <span className="text-muted-foreground tabular-nums">
          {ui("screen.76e547a8fa5463")}
          {totalCount} {ui("screen.f004f1d84cf962")}
        </span>
      </div>

      {/* 2. 搜索框 + 筛选抽屉按钮 */}
      <div className="flex items-center gap-2">
        <div className="relative min-w-0 flex-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            placeholder={ui("screen.4da8755f77bbac")}
            value={query}
            onChange={(e) => onQueryChange(e.target.value)}
            className="h-9 pl-8 text-sm"
          />
          {query && (
            <button
              type="button"
              onClick={() => onQueryChange("")}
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
          className="h-9 shrink-0 gap-1.5 px-3"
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
      </div>

      {/* 3. 选中流量的批量操作条（仅选中时出现） */}
      {selectedFlows.size > 0 && (
        <div className="flex flex-wrap items-center gap-2 rounded-xl border border-primary/30 bg-primary/5 px-3 py-2 text-xs">
          <span className="font-medium tabular-nums">
            {ui("screen.7ecf1cde648680")}
            {selectedFlows.size} {ui("screen.68b6937344542d")}
          </span>
          <div className="ml-auto flex flex-wrap items-center gap-1.5">
            <Button type="button" variant="outline" size="sm" className="h-7 px-2 text-xs" onClick={onOpenLinking}>
              {ui("screen.ab5bc41d5f9382")}
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="h-7 px-2 text-xs"
              disabled={importing}
              onClick={onOpenRepeater}
            >
              {importing ? ui("screen.73a589a315aab8") : ui("screen.f69052b85f5594")}
            </Button>
            <Button type="button" variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={onClearSelectedFlows}>
              {ui("screen.a3c9748924640c")}
            </Button>
          </div>
        </div>
      )}

      {/* 4. 移动端流量卡片流 */}
      {loading && exchanges.length === 0 ? (
        <Card className="py-12 text-center text-muted-foreground text-sm">{ui("screen.4927a53bcc886a")}</Card>
      ) : exchanges.length === 0 ? (
        <Card className="border-dashed py-12 text-center text-muted-foreground text-sm">
          {ui("screen.2e8f51bea742fa")}
        </Card>
      ) : (
        <div className="flex flex-col gap-2">
          {exchanges.map((flow) => {
            const checked = selectedFlows.has(flow.id);
            const pathOnly = flow.url.replace(/^https?:\/\/[^/]+/, "") || "/";
            return (
              <Card
                key={flow.id}
                onClick={() => onSelectDetail(flow)}
                className={cn(
                  "cursor-pointer gap-0 overflow-hidden p-3 transition-colors active:bg-accent/50",
                  checked && "border-primary/40 bg-primary/5",
                )}
              >
                <div className="flex items-center gap-2">
                  <Checkbox
                    checked={checked}
                    aria-label={ui("screen.be085904b7f30c", { v0: flow.id })}
                    onClick={(ev) => ev.stopPropagation()}
                    onCheckedChange={(v) => onToggleFlow(flow, v === true)}
                  />
                  <Badge
                    variant="outline"
                    className={cn("h-5 px-1.5 font-mono text-[10px]", methodBadgeClass(flow.method))}
                  >
                    {flow.method}
                  </Badge>
                  <span className={cn("font-mono font-semibold text-xs tabular-nums", statusClass(flow.status))}>
                    {flow.status}
                  </span>
                  <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                    {fmtBytes(flow.resp_len)}
                  </span>
                  <span className="ml-auto font-mono text-[10px] text-muted-foreground tabular-nums">
                    {fmtShortTime(flow.ts)}
                  </span>
                </div>

                <div className="mt-1.5 truncate font-medium font-mono text-xs">{flow.host}</div>
                <div className="mt-0.5 line-clamp-2 break-all font-mono text-[11px] text-muted-foreground leading-snug">
                  {pathOnly}
                </div>

                <div className="mt-1.5 flex items-center justify-between gap-2 text-[10px] text-muted-foreground">
                  <span className="font-mono">{flow.id}</span>
                  {flow.content_type && <span className="truncate">{flow.content_type}</span>}
                </div>
              </Card>
            );
          })}
        </div>
      )}

      {/* 5. 紧凑分页 */}
      <div className="flex items-center justify-between rounded-xl border bg-card px-3 py-2 text-muted-foreground text-xs">
        <span className="tabular-nums">
          {rangeStart}–{rangeEnd} / {total}
        </span>
        <div className="flex items-center gap-1.5">
          <Button
            type="button"
            variant="outline"
            size="icon"
            className="size-7"
            disabled={page <= 0}
            onClick={() => onPageChange(Math.max(0, page - 1))}
          >
            <ChevronLeftIcon className="size-4" />
          </Button>
          <span className="px-1 tabular-nums">
            {page + 1} / {pageCount}
          </span>
          <Button
            type="button"
            variant="outline"
            size="icon"
            className="size-7"
            disabled={page + 1 >= pageCount}
            onClick={() => onPageChange(Math.min(pageCount - 1, page + 1))}
          >
            <ChevronRightIcon className="size-4" />
          </Button>
        </div>
      </div>

      {/* 6. 底部完整筛选与管理抽屉 */}
      <MobileFilterDrawer open={filterOpen} onOpenChange={setFilterOpen} onReset={onResetFilters}>
        {!taskScoped && hostPickerSlot && <div className="space-y-1.5">{hostPickerSlot}</div>}

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">Host</div>
          <Input placeholder="host…" value={host} onChange={(e) => onHostChange(e.target.value)} />
        </div>

        <div className="grid grid-cols-2 gap-2">
          <div className="space-y-1.5">
            <div className="font-medium text-muted-foreground text-xs">{ui("screen.22b9f0b6621280")}</div>
            <Select value={method} onValueChange={onMethodChange}>
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{ui("screen.470f9e522dbc29")}</SelectItem>
                {methods.map((m) => (
                  <SelectItem key={m} value={m}>
                    {m}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="space-y-1.5">
            <div className="font-medium text-muted-foreground text-xs">{ui("screen.06f7d73412128f")}</div>
            <Select value={statusFilter} onValueChange={onStatusFilterChange}>
              <SelectTrigger className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{ui("screen.27554bb50ad8e5")}</SelectItem>
                {statusBuckets.map((s) => (
                  <SelectItem key={s} value={s}>
                    {s}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{ui("screen.97a1d7b98ba6de")}</div>
          <Input
            placeholder={ui("screen.5cba4dfcb02d73")}
            value={body}
            onChange={(e) => onBodyChange(e.target.value)}
          />
          <Input
            placeholder={ui("screen.acdead918ec785")}
            value={path}
            onChange={(e) => onPathChange(e.target.value)}
          />
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{ui("screen.71150dc5f9bf29")}</div>
          <div className="grid grid-cols-2 gap-2">
            <Input
              type="number"
              min={0}
              placeholder={ui("screen.81ccd8b89d0289")}
              value={respMin}
              onChange={(e) => onRespMinChange(e.target.value)}
            />
            <Input
              type="number"
              min={0}
              placeholder={ui("screen.c0191c7ae4b381")}
              value={respMax}
              onChange={(e) => onRespMaxChange(e.target.value)}
            />
          </div>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{t("pagination.perPage")}</div>
          <Select value={String(size)} onValueChange={(v) => onSizeChange(Number(v))}>
            <SelectTrigger className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {pageSizes.map((n) => (
                <SelectItem key={n} value={String(n)}>
                  {n} {ui("screen.785e3cd53901f4")}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>

        {!taskScoped && (
          <div className="flex flex-wrap gap-2 border-t pt-3">
            <Button
              type="button"
              variant="destructive"
              size="sm"
              className="flex-1"
              disabled={!canDeleteHost || deleting}
              onClick={() => {
                setFilterOpen(false);
                onDeleteHost();
              }}
            >
              <Trash2Icon className="size-3.5" />
              {ui("screen.967568fd42269f")}
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className="flex-1 text-destructive hover:text-destructive"
              disabled={!canDeleteAll || deleting}
              onClick={() => {
                setFilterOpen(false);
                onDeleteAll();
              }}
            >
              <EraserIcon className="size-3.5" />
              {ui("screen.1b590914091ca1")}
            </Button>
          </div>
        )}
      </MobileFilterDrawer>
    </div>
  );
}
