"use client";

import * as React from "react";

import {
  ChevronLeftIcon,
  ChevronRightIcon,
  ClockIcon,
  Loader2Icon,
  SearchIcon,
  SlidersHorizontalIcon,
  Trash2Icon,
  XIcon,
  ZapIcon,
} from "lucide-react";
import { useTranslation } from "react-i18next";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { useUITranslation } from "@/i18n/use-ui-translation";
import type { LLMRecordItem } from "@/lib/types";
import { cn } from "@/lib/utils";
import { MobileFilterDrawer } from "@/mobile/shell/mobile-filter-drawer";

export interface LLMRecordsMobileViewProps {
  records: LLMRecordItem[];
  loading: boolean;
  total: number;
  session: string;
  onSessionChange: (val: string) => void;
  model: string;
  onModelChange: (val: string) => void;
  tasks: { task_id: string; count: number }[];
  pickedTask: string;
  onPickedTaskChange: (val: string) => void;
  size: number;
  onSizeChange: (val: number) => void;
  pageSizes: readonly number[];
  recEnabled: boolean;
  recBusy: boolean;
  onToggleRecording: (next: boolean) => void;
  deleting: boolean;
  onOpenDelete: () => void;
  selectedId?: number;
  onSelect: (rec: LLMRecordItem) => void;
  formatTime: (ts: string) => string;
  formatLatency: (ms: number) => string;
  formatTokens: (n: number) => string;
  page: number;
  totalPages: number;
  rangeStart: number;
  rangeEnd: number;
  onPageChange: (next: number) => void;
}

export function LLMRecordsMobileView(props: LLMRecordsMobileViewProps) {
  const { ui } = useUITranslation();
  const { t } = useTranslation();
  const [filterOpen, setFilterOpen] = React.useState(false);

  const {
    records,
    loading,
    total,
    session,
    onSessionChange,
    model,
    onModelChange,
    tasks,
    pickedTask,
    onPickedTaskChange,
    size,
    onSizeChange,
    pageSizes,
    recEnabled,
    recBusy,
    onToggleRecording,
    deleting,
    onOpenDelete,
    selectedId,
    onSelect,
    formatTime,
    formatLatency,
    formatTokens,
    page,
    totalPages,
    rangeStart,
    rangeEnd,
    onPageChange,
  } = props;

  const activeFilterCount = (model.trim() ? 1 : 0) + (pickedTask ? 1 : 0);

  return (
    <div className="flex flex-col gap-3 pb-2">
      {/* 1. 录制开关与计数条 */}
      <div className="flex items-center justify-between gap-2 rounded-xl border bg-card px-3 py-2">
        <div className="flex items-center gap-2">
          <Switch
            id="mobile-llm-rec-toggle"
            size="sm"
            checked={recEnabled}
            onCheckedChange={onToggleRecording}
            disabled={recBusy}
          />
          <label
            htmlFor="mobile-llm-rec-toggle"
            className={cn(
              "cursor-pointer font-medium text-xs select-none",
              recEnabled ? "text-foreground" : "text-muted-foreground",
            )}
          >
            {recEnabled ? ui("screen.2224a30ee2cdf9") : ui("screen.6744b4c6a9aa00")}
          </label>
        </div>
        <span className="text-muted-foreground text-xs tabular-nums">
          {rangeStart}–{rangeEnd} / {total}
        </span>
      </div>

      {/* 2. 搜索 Session + 筛选抽屉 */}
      <div className="flex items-center gap-2">
        <div className="relative min-w-0 flex-1">
          <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            placeholder={ui("screen.1d657e2e360859")}
            value={session}
            onChange={(e) => onSessionChange(e.target.value)}
            className="h-9 pl-8 text-sm"
          />
          {session && (
            <button
              type="button"
              onClick={() => onSessionChange("")}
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

      {/* 3. LLM 录制卡片流 */}
      {loading && records.length === 0 ? (
        <div className="py-12 text-center">
          <Loader2Icon className="mx-auto size-5 animate-spin text-muted-foreground" />
        </div>
      ) : records.length === 0 ? (
        <Card className="border-dashed py-12 text-center text-muted-foreground text-sm">
          {ui("screen.d4b9daf8e0b415")}
        </Card>
      ) : (
        <div className="flex flex-col gap-2">
          {records.map((rec) => (
            <Card
              key={rec.id}
              onClick={() => onSelect(rec)}
              className={cn(
                "cursor-pointer gap-0 overflow-hidden p-3 transition-colors active:bg-accent/50",
                selectedId === rec.id && "border-primary/40 bg-accent/40",
              )}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  {rec.status === "ok" ? (
                    <Badge variant="secondary" className="h-5 px-1.5 text-[10px] text-emerald-600">
                      OK
                    </Badge>
                  ) : (
                    <Badge variant="destructive" className="h-5 px-1.5 text-[10px]">
                      Error
                    </Badge>
                  )}
                  <Badge variant="outline" className="h-5 px-1.5 font-mono text-[10px]">
                    {rec.worker || "-"}
                  </Badge>
                  {rec.task_id && <span className="font-mono text-[11px] text-muted-foreground">#{rec.task_id}</span>}
                </div>
                <span className="shrink-0 font-mono text-[10px] text-muted-foreground tabular-nums">
                  {formatTime(rec.ts)}
                </span>
              </div>

              <div className="mt-2 flex flex-wrap items-center gap-1.5">
                <span className="break-all font-medium font-mono text-xs">{rec.model || "-"}</span>
                {rec.profile_name && (
                  <Badge variant="secondary" className="h-4 px-1.5 py-0 font-normal text-[10px]">
                    {rec.profile_name}
                  </Badge>
                )}
              </div>

              <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground tabular-nums">
                <span className={cn("inline-flex items-center gap-1", rec.latency_ms > 30000 && "text-amber-500")}>
                  <ClockIcon className="size-3" aria-hidden="true" />
                  {formatLatency(rec.latency_ms)}
                </span>
                <span className="inline-flex items-center gap-1 font-mono">
                  <ZapIcon className="size-3" aria-hidden="true" />
                  {formatTokens(rec.input_tokens)} / {formatTokens(rec.output_tokens)}
                </span>
              </div>
            </Card>
          ))}
        </div>
      )}

      {/* 4. 紧凑分页 */}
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
            {page + 1} / {totalPages}
          </span>
          <Button
            type="button"
            variant="outline"
            size="icon"
            className="size-7"
            disabled={page + 1 >= totalPages}
            onClick={() => onPageChange(Math.min(totalPages - 1, page + 1))}
          >
            <ChevronRightIcon className="size-4" />
          </Button>
        </div>
      </div>

      {/* 5. 底部筛选与清理抽屉 */}
      <MobileFilterDrawer
        open={filterOpen}
        onOpenChange={setFilterOpen}
        onReset={() => {
          onModelChange("");
          onPickedTaskChange("");
        }}
      >
        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">Model</div>
          <Input placeholder="Model" value={model} onChange={(e) => onModelChange(e.target.value)} />
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{ui("screen.09d99720f8d526")}</div>
          <Select value={pickedTask} onValueChange={onPickedTaskChange}>
            <SelectTrigger className="w-full">
              <SelectValue placeholder={ui("screen.09d99720f8d526")} />
            </SelectTrigger>
            <SelectContent>
              {tasks.length === 0 ? (
                <SelectItem value="__none__" disabled>
                  {ui("screen.e393f849bfa17d")}
                </SelectItem>
              ) : (
                tasks.map((item) => (
                  <SelectItem key={item.task_id} value={item.task_id}>
                    #{item.task_id} ({item.count})
                  </SelectItem>
                ))
              )}
            </SelectContent>
          </Select>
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

        <div className="border-t pt-3">
          <Button
            type="button"
            variant="destructive"
            size="sm"
            className="w-full"
            disabled={!pickedTask || deleting}
            onClick={() => {
              setFilterOpen(false);
              onOpenDelete();
            }}
          >
            <Trash2Icon className="size-3.5" />
            {ui("screen.4031e9aeef8be4")}
          </Button>
        </div>
      </MobileFilterDrawer>
    </div>
  );
}
