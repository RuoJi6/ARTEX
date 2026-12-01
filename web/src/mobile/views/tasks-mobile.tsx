"use client";

import * as React from "react";

import Link from "next/link";

import {
  ArchiveIcon,
  ChevronRightIcon,
  ClockIcon,
  GlobeIcon,
  GlobeOffIcon,
  MoreHorizontalIcon,
  PauseIcon,
  PencilIcon,
  PinIcon,
  PinOffIcon,
  PlayIcon,
  SearchIcon,
  SlidersHorizontalIcon,
  StickyNoteIcon,
  Trash2Icon,
  XIcon,
  ZapIcon,
} from "lucide-react";

import { StatusBadge } from "@/components/status-badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/ui/drawer";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import type { DeleteTaskOptions, Task, TaskCategory, TaskStatus } from "@/lib/types";
import { MAX_TASK_REMARK_RUNES } from "@/lib/types";
import { cn } from "@/lib/utils";
import { MobileFilterDrawer } from "@/mobile/shell/mobile-filter-drawer";

const PAUSABLE_STATUSES = new Set<TaskStatus>(["created", "queued", "running"]);
const ARCHIVABLE_STATUSES = new Set<TaskStatus>(["paused", "done", "failed", "timeout"]);

function getControlAction(status: TaskStatus): "pause" | "resume" | null {
  if (status === "paused") return "resume";
  if (PAUSABLE_STATUSES.has(status)) return "pause";
  return null;
}

function isPinned(task: Task): boolean {
  return task.pinned ?? Boolean(task.pinned_at);
}

function fmtTokens(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(n >= 10_000_000 ? 0 : 1)}M`;
  if (n >= 1000) return `${(n / 1000).toFixed(n >= 10000 ? 0 : 1)}k`;
  return String(n);
}

function fmtDuration(sec: number): string {
  if (sec <= 0) return "—";
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = sec % 60;
  if (d > 0) return `${d}d ${h}h`;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

function calcTaskDuration(task: Task, nowSec: number): number {
  const active = Math.max(0, Math.floor(task.active_run_seconds ?? task.run_seconds ?? 0));
  const segmentStart = task.run_segment_started_unix ?? 0;
  if (task.status === "running" && !task.paused && !task.queued && segmentStart > 0) {
    return active + Math.max(0, Math.floor(nowSec - segmentStart));
  }
  return active;
}

export interface TasksMobileViewProps {
  activeTab: string;
  onActiveTabChange: (tab: string) => void;
  tasks: Task[];
  filtered: Task[];
  paginated: Task[];
  nowSec: number;
  categories: TaskCategory[];
  query: string;
  onQueryChange: (q: string) => void;
  statusFilter: TaskStatus | "all";
  onStatusFilterChange: (s: TaskStatus | "all") => void;
  categoryFilter: string;
  onCategoryFilterChange: (c: string) => void;
  statusOptions: readonly { value: TaskStatus; label: string }[];
  uncategorizedValue: string;
  sortField: "id" | "created" | "duration" | "status";
  onSort: (field: "id" | "created" | "duration" | "status") => void;
  onControl: (task: Task, action: "pause" | "resume") => Promise<void>;
  onRename: (task: Task, name: string) => Promise<void>;
  onRemark: (task: Task, remark: string) => Promise<void>;
  onTogglePinned: (task: Task) => Promise<void>;
  onToggleGlobalAssets: (task: Task) => Promise<void>;
  onArchive: (task: Task) => Promise<void>;
  onDelete: (id: string, options: DeleteTaskOptions) => Promise<void>;
  createTaskSlot: React.ReactNode;
  toolsSlot: React.ReactNode;
  paginationSlot: React.ReactNode;
  archivedSlot: React.ReactNode;
}

export function TasksMobileView(props: TasksMobileViewProps) {
  const { t: translate } = useLiveTranslation();
  const [filterOpen, setFilterOpen] = React.useState(false);
  const [controllingId, setControllingId] = React.useState<string | null>(null);
  const [renameTarget, setRenameTarget] = React.useState<Task | null>(null);
  const [renameDraft, setRenameDraft] = React.useState("");
  const [renaming, setRenaming] = React.useState(false);
  const [remarkTarget, setRemarkTarget] = React.useState<Task | null>(null);
  const [remarkDraft, setRemarkDraft] = React.useState("");
  const [remarkSaving, setRemarkSaving] = React.useState(false);
  const [archiveTarget, setArchiveTarget] = React.useState<Task | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<Task | null>(null);
  const [deleteAll, setDeleteAll] = React.useState(false);
  const [deleting, setDeleting] = React.useState(false);

  const {
    activeTab,
    onActiveTabChange,
    tasks,
    filtered,
    paginated,
    nowSec,
    categories,
    query,
    onQueryChange,
    statusFilter,
    onStatusFilterChange,
    categoryFilter,
    onCategoryFilterChange,
    statusOptions,
    uncategorizedValue,
    sortField,
    onSort,
    onControl,
    onRename,
    onRemark,
    onTogglePinned,
    onToggleGlobalAssets,
    onArchive,
    onDelete,
    createTaskSlot,
    toolsSlot,
    paginationSlot,
    archivedSlot,
  } = props;

  const submitRename = async () => {
    if (!renameTarget || renaming) return;
    setRenaming(true);
    try {
      await onRename(renameTarget, renameDraft.trim());
      setRenameTarget(null);
    } finally {
      setRenaming(false);
    }
  };

  const submitRemark = async () => {
    if (!remarkTarget || remarkSaving) return;
    setRemarkSaving(true);
    try {
      await onRemark(remarkTarget, remarkDraft);
      setRemarkTarget(null);
    } finally {
      setRemarkSaving(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget || deleting) return;
    setDeleting(true);
    try {
      await onDelete(deleteTarget.id, {
        delete_assets: deleteAll,
        delete_traffic: deleteAll,
        delete_files: deleteAll,
        delete_findings: deleteAll,
        delete_llm_records: deleteAll,
      });
      setDeleteTarget(null);
      setDeleteAll(false);
    } finally {
      setDeleting(false);
    }
  };

  const activeFilterCount = (statusFilter !== "all" ? 1 : 0) + (categoryFilter !== "all" ? 1 : 0);

  const handleControl = async (task: Task, action: "pause" | "resume") => {
    if (controllingId) return;
    setControllingId(task.id);
    try {
      await onControl(task, action);
    } finally {
      setControllingId(null);
    }
  };

  return (
    <Tabs value={activeTab} onValueChange={onActiveTabChange} className="flex flex-col gap-3 pb-2">
      {/* 顶部切换栏 + 新建任务 */}
      <div className="flex items-center justify-between gap-2">
        <TabsList className="h-9">
          <TabsTrigger value="current" className="px-3 text-xs">
            {translate("taskUI.currentTasks")}
          </TabsTrigger>
          <TabsTrigger value="archived" className="px-3 text-xs">
            {translate("taskUI.archived")}
          </TabsTrigger>
        </TabsList>
        <div className="shrink-0">{createTaskSlot}</div>
      </div>

      <TabsContent value="current" className="mt-0 flex flex-col gap-3">
        {/* 搜索条 + 筛选按钮 */}
        <div className="flex items-center gap-2">
          <div className="relative min-w-0 flex-1">
            <SearchIcon className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              placeholder={translate("taskUI.search")}
              value={query}
              onChange={(e) => onQueryChange(e.target.value)}
              className="h-9 pl-8 text-sm"
            />
            {query && (
              <button
                type="button"
                onClick={() => onQueryChange("")}
                aria-label={translate("taskUI.clearSearch")}
                className="absolute top-1/2 right-2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
              >
                <XIcon className="size-4" />
              </button>
            )}
          </div>
          <Button
            type="button"
            variant={activeFilterCount > 0 ? "default" : "outline"}
            size="sm"
            className="h-9 shrink-0 gap-1.5 px-3"
            onClick={() => setFilterOpen(true)}
          >
            <SlidersHorizontalIcon className="size-3.5" aria-hidden="true" />
            <span>{translate("mobile.filter")}</span>
            {activeFilterCount > 0 && (
              <span className="inline-flex size-4 items-center justify-center rounded-full bg-background/20 font-semibold text-[10px]">
                {activeFilterCount}
              </span>
            )}
          </Button>
        </div>

        {/* 数量提示 */}
        <div className="flex items-center justify-between px-0.5 text-muted-foreground text-xs tabular-nums">
          <span>{translate("taskUI.filteredCount", { visible: filtered.length, total: tasks.length })}</span>
        </div>

        {/* 任务卡片流 */}
        {tasks.length === 0 ? (
          <Card className="flex items-center justify-center border-dashed py-14 text-muted-foreground text-sm">
            {translate("taskUI.empty")}
          </Card>
        ) : filtered.length === 0 ? (
          <Card className="flex items-center justify-center border-dashed py-14 text-muted-foreground text-sm">
            {translate("taskUI.noMatches")}
          </Card>
        ) : (
          <div className="flex flex-col gap-2.5">
            {paginated.map((task) => {
              const pinned = isPinned(task);
              const controlAction = getControlAction(task.status);
              const canArchive = ARCHIVABLE_STATUSES.has(task.status) && !task.queued;
              const goalsPct = task.goals_total ? Math.round(((task.goals_met ?? 0) / task.goals_total) * 100) : null;
              const findingsCount = task.findings;
              const hasSev =
                findingsCount &&
                (findingsCount.critical > 0 ||
                  findingsCount.high > 0 ||
                  findingsCount.medium > 0 ||
                  findingsCount.low > 0);
              const busy = controllingId === task.id;
              const durationSec = calcTaskDuration(task, nowSec);
              const totalTokens = (task.tokens?.input_tokens ?? 0) + (task.tokens?.output_tokens ?? 0);

              return (
                <Card key={task.id} className="gap-0 overflow-hidden p-3.5">
                  {/* 卡片顶行：状态 + ID/分类 + 更多操作（不挤占标题宽度） */}
                  <div className="flex items-center justify-between gap-2">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      {pinned && <PinIcon className="size-3.5 shrink-0 text-primary" aria-hidden="true" />}
                      <StatusBadge
                        domain="task"
                        value={task.status}
                        stopReason={task.stop_reason}
                        dot
                        className="shrink-0 px-1.5 py-0 text-[10px]"
                      />
                      <span className="font-mono text-[11px] text-muted-foreground">#{task.id}</span>
                      {task.category_name && (
                        <Badge variant="secondary" className="h-4 px-1.5 py-0 font-normal text-[10px]">
                          {task.category_name}
                        </Badge>
                      )}
                    </div>

                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <Button type="button" variant="ghost" size="icon-sm" className="-mr-1 size-7 shrink-0">
                          <MoreHorizontalIcon className="size-4" aria-hidden="true" />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem
                          onClick={() => {
                            setRenameDraft(task.name ?? "");
                            setRenameTarget(task);
                          }}
                        >
                          <PencilIcon className="size-4" />
                          {translate("taskUI.rename")}
                        </DropdownMenuItem>
                        <DropdownMenuItem
                          onClick={() => {
                            setRemarkDraft(task.remark ?? "");
                            setRemarkTarget(task);
                          }}
                        >
                          <StickyNoteIcon className="size-4" />
                          {translate("taskUI.remark")}
                        </DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void onTogglePinned(task)}>
                          {pinned ? <PinOffIcon className="size-4" /> : <PinIcon className="size-4" />}
                          {pinned ? translate("taskUI.unpin") : translate("taskUI.pin")}
                        </DropdownMenuItem>
                        <DropdownMenuItem onClick={() => void onToggleGlobalAssets(task)}>
                          {task.share_global_assets ? (
                            <GlobeOffIcon className="size-4" />
                          ) : (
                            <GlobeIcon className="size-4" />
                          )}
                          {task.share_global_assets
                            ? translate("taskUI.stopSharing")
                            : translate("taskUI.startSharing")}
                        </DropdownMenuItem>
                        {canArchive && (
                          <DropdownMenuItem onClick={() => setArchiveTarget(task)}>
                            <ArchiveIcon className="size-4" />
                            {translate("taskUI.archiveTask")}
                          </DropdownMenuItem>
                        )}
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          className="text-destructive focus:text-destructive"
                          onClick={() => {
                            setDeleteAll(false);
                            setDeleteTarget(task);
                          }}
                        >
                          <Trash2Icon className="size-4" />
                          {translate("taskUI.delete")}
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </div>

                  {/* 第 2 行：全宽完整展示任务名称（支持 2 行换行） */}
                  <Link href={`/function/tasks/detail?id=${task.id}`} prefetch={false} className="mt-1.5 block">
                    <div className="line-clamp-2 font-semibold text-sm leading-snug">
                      {task.name ? task.name : task.description}
                    </div>
                  </Link>

                  {/* 目标摘要 */}
                  {(task.goal || (task.name && task.description)) && (
                    <p className="mt-1 line-clamp-2 text-muted-foreground text-xs leading-relaxed">
                      {task.goal ? task.goal : task.description}
                    </p>
                  )}

                  {/* 运行时间 & Token 用量 */}
                  <div className="mt-2.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-muted-foreground tabular-nums">
                    <span className="inline-flex items-center gap-1">
                      <ClockIcon className="size-3 shrink-0" aria-hidden="true" />
                      <span>{translate("taskUI.duration")}</span>
                      <span className="font-mono font-medium text-foreground">{fmtDuration(durationSec)}</span>
                    </span>
                    <span className="inline-flex items-center gap-1">
                      <ZapIcon className="size-3 shrink-0" aria-hidden="true" />
                      <span>Token</span>
                      <span className="font-mono font-medium text-foreground">
                        {totalTokens > 0 ? fmtTokens(totalTokens) : "—"}
                      </span>
                    </span>
                  </div>

                  {/* 进度与漏洞严重度指标 */}
                  <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-[11px]">
                    {goalsPct !== null ? (
                      <div className="flex min-w-0 flex-1 items-center gap-2">
                        <Progress value={goalsPct} className="h-1.5 max-w-28 flex-1" />
                        <span className="text-muted-foreground tabular-nums">
                          {task.goals_met ?? 0}/{task.goals_total}
                        </span>
                      </div>
                    ) : (
                      <span className="text-muted-foreground">
                        {translate("taskUI.workers")}: {task.in_flight ?? 0}
                      </span>
                    )}

                    {hasSev && findingsCount && (
                      <div className="flex items-center gap-1 font-mono text-[10px] tabular-nums">
                        {findingsCount.critical > 0 && (
                          <span className="rounded bg-rose-500/15 px-1.5 py-0.5 text-rose-600 dark:text-rose-400">
                            C {findingsCount.critical}
                          </span>
                        )}
                        {findingsCount.high > 0 && (
                          <span className="rounded bg-red-500/15 px-1.5 py-0.5 text-red-600 dark:text-red-400">
                            H {findingsCount.high}
                          </span>
                        )}
                        {findingsCount.medium > 0 && (
                          <span className="rounded bg-amber-500/15 px-1.5 py-0.5 text-amber-600 dark:text-amber-400">
                            M {findingsCount.medium}
                          </span>
                        )}
                        {findingsCount.low > 0 && (
                          <span className="rounded bg-slate-500/15 px-1.5 py-0.5 text-slate-600 dark:text-slate-400">
                            L {findingsCount.low}
                          </span>
                        )}
                      </div>
                    )}
                  </div>

                  {/* 底部操作条 */}
                  <div className="mt-3 flex items-center gap-2 border-t pt-2.5">
                    {controlAction && (
                      <Button
                        type="button"
                        size="sm"
                        variant={controlAction === "resume" ? "default" : "outline"}
                        className="h-8 flex-1 text-xs"
                        disabled={busy}
                        onClick={() => void handleControl(task, controlAction)}
                      >
                        {controlAction === "pause" ? (
                          <PauseIcon className="size-3.5" aria-hidden="true" />
                        ) : (
                          <PlayIcon className="size-3.5" aria-hidden="true" />
                        )}
                        {controlAction === "pause" ? translate("taskUI.pause") : translate("taskUI.resume")}
                      </Button>
                    )}
                    <Button
                      asChild
                      size="sm"
                      variant="secondary"
                      className={cn("h-8 text-xs", controlAction ? "flex-1" : "w-full")}
                    >
                      <Link href={`/function/tasks/detail?id=${task.id}`} prefetch={false}>
                        <span>{translate("mobile.tasks.openDetail")}</span>
                        <ChevronRightIcon className="size-3.5" aria-hidden="true" />
                      </Link>
                    </Button>
                  </div>
                </Card>
              );
            })}
          </div>
        )}

        {/* 分页 */}
        <div className="pt-1">{paginationSlot}</div>
      </TabsContent>

      <TabsContent value="archived" className="mt-0">
        {archivedSlot}
      </TabsContent>

      {/* 底部筛选与管理抽屉 */}
      <MobileFilterDrawer
        open={filterOpen}
        onOpenChange={setFilterOpen}
        onReset={() => {
          onStatusFilterChange("all");
          onCategoryFilterChange("all");
        }}
      >
        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{translate("taskUI.status")}</div>
          <Select value={statusFilter} onValueChange={(v) => onStatusFilterChange(v as TaskStatus | "all")}>
            <SelectTrigger className="w-full">
              <SelectValue placeholder={translate("taskUI.status")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="all">{translate("taskUI.allStates")}</SelectItem>
                {statusOptions.map((s) => (
                  <SelectItem key={s.value} value={s.value}>
                    {translate(s.label)}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{translate("taskUI.category")}</div>
          <Select value={categoryFilter} onValueChange={onCategoryFilterChange}>
            <SelectTrigger className="w-full">
              <SelectValue placeholder={translate("taskUI.category")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="all">{translate("taskUI.allCategories")}</SelectItem>
                <SelectItem value={uncategorizedValue}>{translate("taskUI.uncategorized")}</SelectItem>
                {categories.map((category) => (
                  <SelectItem key={category.id} value={String(category.id)}>
                    {category.name}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>

        <div className="space-y-1.5">
          <div className="font-medium text-muted-foreground text-xs">{translate("mobile.tasks.sort")}</div>
          <div className="grid grid-cols-2 gap-1.5">
            {(
              [
                { key: "created", label: translate("taskUI.createdAt") },
                { key: "status", label: translate("taskUI.status") },
                { key: "duration", label: translate("taskUI.duration") },
                { key: "id", label: "ID" },
              ] as const
            ).map((opt) => (
              <Button
                key={opt.key}
                type="button"
                size="sm"
                variant={sortField === opt.key ? "default" : "outline"}
                className="h-9 text-xs"
                onClick={() => onSort(opt.key)}
              >
                {opt.label}
              </Button>
            ))}
          </div>
        </div>

        <div className="space-y-2 border-t pt-3">
          <div className="font-medium text-muted-foreground text-xs">{translate("mobile.tasks.tools")}</div>
          <div className="flex flex-wrap gap-2">{toolsSlot}</div>
        </div>
      </MobileFilterDrawer>

      {/* 重命名任务底部抽屉 */}
      <Drawer open={renameTarget !== null} onOpenChange={(open) => !open && setRenameTarget(null)}>
        <DrawerContent className="mobile-safe-bottom">
          <DrawerHeader className="border-b pb-3 text-left">
            <DrawerTitle>{translate("taskUI.rename")}</DrawerTitle>
            <DrawerDescription>{translate("taskUI.renameHelp")}</DrawerDescription>
          </DrawerHeader>
          <div className="space-y-2 px-4 py-4">
            <Label htmlFor="mobile-task-rename">{translate("taskUI.name")}</Label>
            <Input
              id="mobile-task-rename"
              value={renameDraft}
              maxLength={120}
              onChange={(e) => setRenameDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") void submitRename();
              }}
              placeholder={renameTarget?.description ?? ""}
            />
          </div>
          <DrawerFooter className="flex-row gap-2 border-t pt-3">
            <Button type="button" variant="outline" className="flex-1" onClick={() => setRenameTarget(null)}>
              {translate("taskUI.cancel")}
            </Button>
            <Button type="button" className="flex-1" disabled={renaming} onClick={() => void submitRename()}>
              {renaming ? translate("taskUI.saving") : translate("taskUI.saveChanges")}
            </Button>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>

      {/* 编辑备注底部抽屉 */}
      <Drawer open={remarkTarget !== null} onOpenChange={(open) => !open && setRemarkTarget(null)}>
        <DrawerContent className="mobile-safe-bottom">
          <DrawerHeader className="border-b pb-3 text-left">
            <DrawerTitle>{translate("taskUI.remark")}</DrawerTitle>
            <DrawerDescription>{remarkTarget?.name || remarkTarget?.description}</DrawerDescription>
          </DrawerHeader>
          <div className="space-y-2 px-4 py-4">
            <Textarea
              value={remarkDraft}
              maxLength={MAX_TASK_REMARK_RUNES}
              className="min-h-28"
              onChange={(e) => setRemarkDraft(e.target.value)}
              placeholder={translate("taskUI.remark")}
            />
          </div>
          <DrawerFooter className="flex-row gap-2 border-t pt-3">
            <Button type="button" variant="outline" className="flex-1" onClick={() => setRemarkTarget(null)}>
              {translate("taskUI.cancel")}
            </Button>
            <Button type="button" className="flex-1" disabled={remarkSaving} onClick={() => void submitRemark()}>
              {remarkSaving ? translate("taskUI.saving") : translate("taskUI.saveChanges")}
            </Button>
          </DrawerFooter>
        </DrawerContent>
      </Drawer>

      {/* 归档确认弹窗 */}
      <AlertDialog open={archiveTarget !== null} onOpenChange={(open) => !open && setArchiveTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{translate("taskUI.archiveTask")}</AlertDialogTitle>
            <AlertDialogDescription>{translate("taskUI.archiveHelp")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{translate("taskUI.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (archiveTarget) void onArchive(archiveTarget);
                setArchiveTarget(null);
              }}
            >
              {translate("taskUI.confirmArchive")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      {/* 删除任务确认弹窗 */}
      <AlertDialog open={deleteTarget !== null} onOpenChange={(open) => !open && setDeleteTarget(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{translate("taskUI.delete")}</AlertDialogTitle>
            <AlertDialogDescription>
              #{deleteTarget?.id} · {deleteTarget?.name || deleteTarget?.description}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <label
            htmlFor="mobile-task-delete-all"
            className="flex items-start gap-2 rounded-lg border bg-muted/30 p-3 text-xs"
          >
            <Checkbox
              id="mobile-task-delete-all"
              checked={deleteAll}
              onCheckedChange={(v) => setDeleteAll(v === true)}
              className="mt-0.5 shrink-0"
            />
            <span className="space-y-0.5">
              <span className="block font-medium text-foreground">{translate("taskUI.deleteAll")}</span>
              <span className="block text-muted-foreground">{translate("taskUI.deleteAllHelp")}</span>
            </span>
          </label>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={deleting}>{translate("taskUI.cancel")}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={deleting}
              onClick={(e) => {
                e.preventDefault();
                void confirmDelete();
              }}
            >
              {deleting ? translate("taskUI.deleting") : translate("taskUI.delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Tabs>
  );
}
