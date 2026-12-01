"use client";

import type * as React from "react";

import { BarChart3Icon, ChevronLeftIcon, ChevronRightIcon, Loader2Icon, SearchIcon, XIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { useUITranslation } from "@/i18n/use-ui-translation";
import type { CommandRecord } from "@/lib/types";
import { cn } from "@/lib/utils";

export interface CommandsMobileViewProps {
  commands: CommandRecord[];
  loading: boolean;
  total: number;
  query: string;
  onQueryChange: (val: string) => void;
  taskFilter: string;
  onTaskFilterChange: (val: string) => void;
  onOpenStats: () => void;
  selectedId?: number;
  onSelect: (cmd: CommandRecord) => void;
  formatTime: (ts: string) => string;
  formatPreview: (raw: string) => string;
  page: number;
  totalPages: number;
  rangeStart: number;
  rangeEnd: number;
  onPageChange: (next: number) => void;
}

export function CommandsMobileView(props: CommandsMobileViewProps) {
  const { ui } = useUITranslation();
  const {
    commands,
    loading,
    total,
    query,
    onQueryChange,
    taskFilter,
    onTaskFilterChange,
    onOpenStats,
    selectedId,
    onSelect,
    formatTime,
    formatPreview,
    page,
    totalPages,
    rangeStart,
    rangeEnd,
    onPageChange,
  } = props;

  return (
    <div className="flex flex-col gap-3 pb-2">
      {/* 搜索 + 任务 ID + 统计 */}
      <div className="flex flex-col gap-2">
        <div className="flex items-center gap-2">
          <div className="relative min-w-0 flex-1">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              placeholder={ui("screen.fd6d531d08475a")}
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
          <Button type="button" variant="outline" size="sm" className="h-9 shrink-0 gap-1 px-2.5" onClick={onOpenStats}>
            <BarChart3Icon className="size-4" aria-hidden="true" />
            <span>{ui("screen.89abe8c6ac1314")}</span>
          </Button>
        </div>

        <div className="flex items-center justify-between gap-2">
          <Input
            placeholder={ui("screen.68c60746f1d0ac")}
            className="h-8 w-36 text-xs"
            value={taskFilter}
            onChange={(e) => onTaskFilterChange(e.target.value.replace(/\D/g, ""))}
          />
          <span className="text-muted-foreground text-xs tabular-nums">
            {rangeStart}–{rangeEnd} / {total}
          </span>
        </div>
      </div>

      {/* 命令卡片流 */}
      {loading && commands.length === 0 ? (
        <div className="py-12 text-center">
          <Loader2Icon className="mx-auto size-5 animate-spin text-muted-foreground" />
        </div>
      ) : commands.length === 0 ? (
        <Card className="border-dashed py-12 text-center text-muted-foreground text-sm">
          {ui("screen.005250ab54771a")}
        </Card>
      ) : (
        <div className="flex flex-col gap-2">
          {commands.map((cmd) => (
            <Card
              key={cmd.id}
              onClick={() => onSelect(cmd)}
              className={cn(
                "cursor-pointer gap-0 overflow-hidden p-3 transition-colors active:bg-accent/50",
                selectedId === cmd.id && "border-primary/40 bg-accent/40",
              )}
            >
              <div className="flex items-center justify-between gap-2">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <Badge variant="secondary" className="h-5 px-1.5 font-mono text-[11px]">
                    {cmd.tool || "-"}
                  </Badge>
                  <Badge variant="outline" className="h-5 px-1.5 font-mono text-[10px]">
                    {cmd.worker || "-"}
                  </Badge>
                  <span className="font-mono text-[11px] text-muted-foreground">#{cmd.exploration_id}</span>
                </div>
                {cmd.is_error ? (
                  <Badge variant="destructive" className="h-5 shrink-0 px-1.5 text-[10px]">
                    {ui("screen.28384d7afd2e4f")}
                  </Badge>
                ) : (
                  <Badge variant="secondary" className="h-5 shrink-0 px-1.5 text-[10px] text-emerald-600">
                    {ui("screen.053461ce86d265")}
                  </Badge>
                )}
              </div>

              <code className="mt-2 block line-clamp-2 break-all rounded-md bg-muted/60 px-2 py-1.5 font-mono text-xs leading-snug">
                {formatPreview(cmd.command)}
              </code>

              <div className="mt-1.5 text-right font-mono text-[10px] text-muted-foreground tabular-nums">
                {formatTime(cmd.created_at)}
              </div>
            </Card>
          ))}
        </div>
      )}

      {/* 紧凑分页 */}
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
    </div>
  );
}
