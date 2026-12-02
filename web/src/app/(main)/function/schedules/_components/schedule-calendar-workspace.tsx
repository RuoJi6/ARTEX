"use client";

import * as React from "react";

import Link from "next/link";

import type { TFunction } from "i18next";
import {
  CalendarIcon,
  ChevronLeft,
  ChevronRight,
  ClockIcon,
  CopyIcon,
  HistoryIcon,
  ListChecksIcon,
  Pause,
  PencilIcon,
  Play,
  Plus,
  RouteIcon,
  Search,
  Trash2,
  XIcon,
  Zap,
} from "lucide-react";

import { formatProxyRouteSummary } from "@/components/proxy-route-selector";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import type { ScheduleInput } from "@/lib/api";
import {
  addDaysToDateKey,
  buildMonthGridDateKeys,
  buildScheduleInputFromDrag,
  buildWeekDateKeys,
  type CalendarClockMode,
  type CalendarEventOccurrence,
  type CalendarViewMode,
  expandSchedulesForDateKeys,
  formatGMTOffset,
  formatMinutesAsClock,
  layoutDayTimedEvents,
  makeDateKey,
  parseDateKey,
  resolveDisplayOffsetMinutes,
  toZonedParts,
} from "@/lib/schedule-calendar";
import { scheduleDisplay } from "@/lib/schedule-display";
import type { ProxyPoolEntry, Task, TaskSchedule } from "@/lib/types";
import { cn } from "@/lib/utils";

const HOUR_HEIGHT = 56; // px per hour
const ALL_STATUSES: TaskSchedule["status"][] = ["running", "waiting", "outside", "paused", "completed", "error"];

const STATUS_STYLE: Record<
  TaskSchedule["status"],
  {
    card: string;
    cardSelected: string;
    dot: string;
    pill: string;
  }
> = {
  running: {
    card: "border-emerald-300/90 bg-emerald-50/90 text-emerald-950 hover:bg-emerald-100/90 dark:border-emerald-800 dark:bg-emerald-950/60 dark:text-emerald-100 dark:hover:bg-emerald-900/60",
    cardSelected: "ring-2 ring-emerald-500/70 bg-emerald-100 dark:bg-emerald-900/80",
    dot: "bg-emerald-500",
    pill: "border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-300",
  },
  waiting: {
    card: "border-blue-300/90 bg-blue-50/90 text-blue-950 hover:bg-blue-100/90 dark:border-blue-800 dark:bg-blue-950/60 dark:text-blue-100 dark:hover:bg-blue-900/60",
    cardSelected: "ring-2 ring-blue-500/70 bg-blue-100 dark:bg-blue-900/80",
    dot: "bg-blue-500",
    pill: "border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-800 dark:bg-blue-950/50 dark:text-blue-300",
  },
  outside: {
    card: "border-orange-300/90 bg-orange-50/90 text-orange-950 hover:bg-orange-100/90 dark:border-orange-800 dark:bg-orange-950/60 dark:text-orange-100 dark:hover:bg-orange-900/60",
    cardSelected: "ring-2 ring-orange-500/70 bg-orange-100 dark:bg-orange-900/80",
    dot: "bg-orange-500",
    pill: "border-orange-200 bg-orange-50 text-orange-700 dark:border-orange-800 dark:bg-orange-950/50 dark:text-orange-300",
  },
  completed: {
    card: "border-sky-300/90 bg-sky-50/90 text-sky-950 hover:bg-sky-100/90 dark:border-sky-800 dark:bg-sky-950/60 dark:text-sky-100 dark:hover:bg-sky-900/60",
    cardSelected: "ring-2 ring-sky-500/70 bg-sky-100 dark:bg-sky-900/80",
    dot: "bg-sky-500",
    pill: "border-sky-200 bg-sky-50 text-sky-700 dark:border-sky-800 dark:bg-sky-950/50 dark:text-sky-300",
  },
  paused: {
    card: "border-slate-300/90 bg-slate-100/90 text-slate-800 hover:bg-slate-200/80 dark:border-slate-700 dark:bg-slate-800/70 dark:text-slate-200 dark:hover:bg-slate-800",
    cardSelected: "ring-2 ring-slate-400/70 bg-slate-200/90 dark:bg-slate-700/80",
    dot: "bg-slate-400",
    pill: "border-slate-200 bg-slate-100 text-slate-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300",
  },
  error: {
    card: "border-rose-300/90 bg-rose-50/90 text-rose-950 hover:bg-rose-100/90 dark:border-rose-800 dark:bg-rose-950/60 dark:text-rose-100 dark:hover:bg-rose-900/60",
    cardSelected: "ring-2 ring-rose-500/70 bg-rose-100 dark:bg-rose-900/80",
    dot: "bg-rose-500",
    pill: "border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800 dark:bg-rose-950/50 dark:text-rose-300",
  },
};

type DragState = {
  occurrence: CalendarEventOccurrence;
  mode: "move" | "resize";
  originClientX: number;
  originClientY: number;
  originDayIndex: number;
  previewDateKey: string;
  previewStartMin: number;
  previewEndMin: number;
  moved: boolean;
};

function formatDurationBadge(minutes: number, translate: TFunction): string {
  const safe = Math.max(0, Math.round(minutes));
  const h = Math.floor(safe / 60);
  const m = safe % 60;
  if (h > 0 && m > 0) return translate("schedule.calendar.durationHoursMinutes", { hours: h, minutes: m });
  if (h > 0) return translate("schedule.calendar.durationHours", { hours: h });
  return translate("schedule.calendar.durationMinutes", { minutes: m });
}

function formatHourGutter(hour: number, isEn: boolean): string {
  if (!isEn) return `${String(hour).padStart(2, "0")}:00`;
  if (hour === 0) return "12 am";
  if (hour < 12) return `${hour} am`;
  if (hour === 12) return "12 pm";
  return `${hour - 12} pm`;
}

export function ScheduleCalendarWorkspace({
  schedules,
  tasks,
  proxyPool,
  serverTimeISO,
  serverUtcOffsetMinutes,
  query,
  onQueryChange,
  onCreateNew,
  onCreateAtSlot,
  onEdit,
  onDuplicate,
  onAction,
  onDelete,
  onQuickUpdateSchedule,
  onLoadTimeline,
  renderTimeline,
  listViewContent,
}: {
  schedules: TaskSchedule[];
  tasks: Task[];
  proxyPool: ProxyPoolEntry[];
  serverTimeISO?: string;
  serverUtcOffsetMinutes?: number;
  query: string;
  onQueryChange: (q: string) => void;
  onCreateNew: () => void;
  onCreateAtSlot: (dateKey: string, startMin: number, endMin: number) => void;
  onEdit: (item: TaskSchedule) => void;
  onDuplicate: (item: TaskSchedule) => void;
  onAction: (id: number, type: "pause" | "resume" | "run") => Promise<void>;
  onDelete: (id: number) => Promise<void>;
  onQuickUpdateSchedule: (id: number, input: ScheduleInput) => Promise<void>;
  onLoadTimeline: (id: number) => Promise<void>;
  renderTimeline: (id: number) => React.ReactNode;
  listViewContent: React.ReactNode;
}) {
  const { t: translate, i18n, isEn } = useLiveTranslation();
  const locale = i18n.resolvedLanguage ?? "zh-CN";
  const { statusText, timezoneLabel, windowLabel, formatDateValue } = scheduleDisplay(translate, locale);

  // Calibrate server clock offset (ms) when server_time arrives.
  const [clockOffsetMs, setClockOffsetMs] = React.useState(0);
  const [tickNowMs, setTickNowMs] = React.useState(() => Date.now());
  React.useEffect(() => {
    if (!serverTimeISO) return;
    const parsed = Date.parse(serverTimeISO);
    if (!Number.isNaN(parsed)) {
      setClockOffsetMs(parsed - Date.now());
      setTickNowMs(Date.now());
    }
  }, [serverTimeISO]);
  React.useEffect(() => {
    const timer = setInterval(() => setTickNowMs(Date.now()), 30_000);
    return () => clearInterval(timer);
  }, []);

  const serverOffset = serverUtcOffsetMinutes ?? -new Date().getTimezoneOffset();
  const [clockMode, setClockMode] = React.useState<CalendarClockMode>("server");
  const displayOffset = resolveDisplayOffsetMinutes(clockMode, serverOffset);
  const calibratedNowMs = tickNowMs + clockOffsetMs;
  const nowParts = toZonedParts(calibratedNowMs, displayOffset);
  const todayKey = nowParts.dateKey;
  const nowMinutes = nowParts.hour * 60 + nowParts.minute;

  const [viewMode, setViewMode] = React.useState<CalendarViewMode>("week");
  const [anchorDateKey, setAnchorDateKey] = React.useState<string>(todayKey);
  const initializedAnchor = React.useRef(false);
  React.useEffect(() => {
    if (!initializedAnchor.current && serverTimeISO) {
      initializedAnchor.current = true;
      setAnchorDateKey(todayKey);
    }
  }, [serverTimeISO, todayKey]);

  const anchorParts = parseDateKey(anchorDateKey) ?? {
    year: nowParts.year,
    month: nowParts.month,
    day: nowParts.day,
  };
  const [miniMonth, setMiniMonth] = React.useState<{ year: number; month: number }>({
    year: anchorParts.year,
    month: anchorParts.month,
  });
  React.useEffect(() => {
    setMiniMonth({ year: anchorParts.year, month: anchorParts.month });
  }, [anchorParts.year, anchorParts.month]);

  const [enabledStatuses, setEnabledStatuses] = React.useState<Record<TaskSchedule["status"], boolean>>({
    running: true,
    waiting: true,
    outside: true,
    paused: true,
    completed: true,
    error: true,
  });
  const [selectedOccurrence, setSelectedOccurrence] = React.useState<CalendarEventOccurrence | null>(null);
  const [popoverTimelineOpen, setPopoverTimelineOpen] = React.useState(false);
  const [dragState, setDragState] = React.useState<DragState | null>(null);
  const gridBodyRef = React.useRef<HTMLDivElement>(null);
  const dayColumnsRef = React.useRef<HTMLDivElement>(null);

  // Scroll the week/day time grid near current server hour (or 07:00) on view entry.
  React.useEffect(() => {
    if (viewMode !== "week" && viewMode !== "day") return;
    const el = gridBodyRef.current;
    if (!el) return;
    const targetHour = Math.max(0, Math.min(18, nowParts.hour >= 6 ? nowParts.hour - 2 : 7));
    el.scrollTop = targetHour * HOUR_HEIGHT;
  }, [viewMode]); // intentionally run on view switch

  const taskById = React.useMemo(() => {
    const map = new Map<number, Task>();
    for (const t of tasks) {
      map.set(Number(t.id), t);
    }
    return map;
  }, [tasks]);

  // Filter schedules by search query + status checkboxes.
  const searchMatchedSchedules = React.useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return schedules;
    return schedules.filter((item) =>
      [item.name, item.remark ?? "", String(item.id), ...item.task_ids.map(String)]
        .join(" ")
        .toLowerCase()
        .includes(q),
    );
  }, [schedules, query]);

  const statusCounts = React.useMemo(() => {
    const counts: Record<TaskSchedule["status"], number> = {
      running: 0,
      waiting: 0,
      outside: 0,
      paused: 0,
      completed: 0,
      error: 0,
    };
    for (const s of searchMatchedSchedules) {
      if (s.status in counts) counts[s.status] += 1;
    }
    return counts;
  }, [searchMatchedSchedules]);

  const visibleSchedules = React.useMemo(
    () => searchMatchedSchedules.filter((s) => enabledStatuses[s.status] !== false),
    [searchMatchedSchedules, enabledStatuses],
  );

  // Visible date keys for current view.
  const visibleDateKeys = React.useMemo(() => {
    if (viewMode === "day") return [anchorDateKey];
    if (viewMode === "week") return buildWeekDateKeys(anchorDateKey);
    return buildMonthGridDateKeys(anchorParts.year, anchorParts.month);
  }, [viewMode, anchorDateKey, anchorParts.year, anchorParts.month]);

  const occurrences = React.useMemo(
    () => expandSchedulesForDateKeys(visibleSchedules, visibleDateKeys, displayOffset, serverOffset),
    [visibleSchedules, visibleDateKeys, displayOffset, serverOffset],
  );

  // Mini month calendar dots.
  const miniMonthKeys = React.useMemo(
    () => buildMonthGridDateKeys(miniMonth.year, miniMonth.month),
    [miniMonth.year, miniMonth.month],
  );
  const miniMonthDotDays = React.useMemo(() => {
    const occs = expandSchedulesForDateKeys(visibleSchedules, miniMonthKeys, displayOffset, serverOffset);
    const set = new Set<string>();
    for (const o of occs) set.add(o.dateKey);
    return set;
  }, [visibleSchedules, miniMonthKeys, displayOffset, serverOffset]);

  // Upcoming schedules for "Up next" sidebar list.
  const upcomingItems = React.useMemo(() => {
    return visibleSchedules
      .filter((s) => s.enabled && s.status !== "completed" && (s.status === "running" || s.next_start))
      .map((s) => {
        const nextMs = s.next_start ? Date.parse(s.next_start) : calibratedNowMs;
        const deltaMs = s.status === "running" ? 0 : nextMs - calibratedNowMs;
        return { schedule: s, deltaMs, nextMs };
      })
      .sort((a, b) => a.deltaMs - b.deltaMs)
      .slice(0, 5);
  }, [visibleSchedules, calibratedNowMs]);

  const formatCountdown = (deltaMs: number, status: TaskSchedule["status"]) => {
    if (status === "running" || deltaMs <= 0) return translate("schedule.calendar.nowRunning");
    const mins = Math.max(1, Math.round(deltaMs / 60_000));
    if (mins < 60) return translate("schedule.calendar.inMinutes", { count: mins });
    const hrs = Math.round(mins / 60);
    if (hrs < 48) return translate("schedule.calendar.inHours", { count: hrs });
    return translate("schedule.calendar.inDays", { count: Math.round(hrs / 24) });
  };

  // Period header label (e.g. "Nov – Dec 2026" or "2026年12月").
  const headerRangeLabel = React.useMemo(() => {
    const fmtMonthYear = (y: number, m: number) =>
      new Intl.DateTimeFormat(locale, { year: "numeric", month: "short" }).format(new Date(Date.UTC(y, m - 1, 15)));
    if (viewMode === "day") {
      return formatDateValue(anchorDateKey);
    }
    if (viewMode === "week") {
      const first = parseDateKey(visibleDateKeys[0]);
      const last = parseDateKey(visibleDateKeys[visibleDateKeys.length - 1]);
      if (first && last) {
        if (first.year === last.year && first.month === last.month) {
          return fmtMonthYear(first.year, first.month);
        }
        const m1 = new Intl.DateTimeFormat(locale, { month: "short" }).format(
          new Date(Date.UTC(first.year, first.month - 1, 15)),
        );
        const m2 = new Intl.DateTimeFormat(locale, { month: "short" }).format(
          new Date(Date.UTC(last.year, last.month - 1, 15)),
        );
        return `${m1} – ${m2} ${last.year}`;
      }
    }
    return new Intl.DateTimeFormat(locale, { year: "numeric", month: "long" }).format(
      new Date(Date.UTC(anchorParts.year, anchorParts.month - 1, 15)),
    );
  }, [viewMode, anchorDateKey, visibleDateKeys, anchorParts.year, anchorParts.month, locale, formatDateValue]);

  const navigatePeriod = (dir: -1 | 1) => {
    if (viewMode === "day") {
      setAnchorDateKey(addDaysToDateKey(anchorDateKey, dir));
    } else if (viewMode === "week") {
      setAnchorDateKey(addDaysToDateKey(anchorDateKey, dir * 7));
    } else {
      const d = new Date(Date.UTC(anchorParts.year, anchorParts.month - 1 + dir, 1));
      setAnchorDateKey(makeDateKey(d.getUTCFullYear(), d.getUTCMonth() + 1, 1));
    }
  };

  const shiftMiniMonth = (dir: -1 | 1) => {
    const d = new Date(Date.UTC(miniMonth.year, miniMonth.month - 1 + dir, 1));
    setMiniMonth({ year: d.getUTCFullYear(), month: d.getUTCMonth() + 1 });
  };

  // Drag-to-move and drag-to-resize handlers for Week/Day grid.
  React.useEffect(() => {
    if (!dragState) return;
    const handleMove = (e: PointerEvent) => {
      const dx = e.clientX - dragState.originClientX;
      const dy = e.clientY - dragState.originClientY;
      const moved = dragState.moved || Math.abs(dx) > 4 || Math.abs(dy) > 4;
      const deltaMinutes = Math.round(((dy / HOUR_HEIGHT) * 60) / 15) * 15;

      if (dragState.mode === "resize") {
        const nextEnd = Math.max(
          dragState.occurrence.startMin + 15,
          Math.min(1440, dragState.occurrence.endMin + deltaMinutes),
        );
        setDragState((prev) => (prev ? { ...prev, previewEndMin: nextEnd, moved } : null));
        return;
      }

      // Move mode (supports vertical time shift + horizontal day column shift in Week view)
      let nextDateKey = dragState.occurrence.dateKey;
      if (viewMode === "week" && dayColumnsRef.current) {
        const rect = dayColumnsRef.current.getBoundingClientRect();
        if (rect.width > 0) {
          const colW = rect.width / visibleDateKeys.length;
          const colIdx = Math.max(0, Math.min(visibleDateKeys.length - 1, Math.floor((e.clientX - rect.left) / colW)));
          nextDateKey = visibleDateKeys[colIdx];
        }
      }
      const dur = dragState.occurrence.endMin - dragState.occurrence.startMin;
      const nextStart = Math.max(0, Math.min(1440 - dur, dragState.occurrence.startMin + deltaMinutes));
      setDragState((prev) =>
        prev
          ? {
              ...prev,
              previewDateKey: nextDateKey,
              previewStartMin: nextStart,
              previewEndMin: nextStart + dur,
              moved,
            }
          : null,
      );
    };

    const handleUp = () => {
      const current = dragState;
      setDragState(null);
      if (!current.moved) {
        // Treat as a click -> open detail popover.
        setPopoverTimelineOpen(false);
        setSelectedOccurrence(current.occurrence);
        return;
      }
      const changed =
        current.previewDateKey !== current.occurrence.dateKey ||
        current.previewStartMin !== current.occurrence.startMin ||
        current.previewEndMin !== current.occurrence.endMin;
      if (!changed) return;
      const payload = buildScheduleInputFromDrag(
        current.occurrence,
        current.previewDateKey,
        current.previewStartMin,
        current.previewEndMin,
        displayOffset,
        serverOffset,
      );
      void onQuickUpdateSchedule(current.occurrence.scheduleId, payload);
    };

    window.addEventListener("pointermove", handleMove);
    window.addEventListener("pointerup", handleUp, { once: true });
    return () => {
      window.removeEventListener("pointermove", handleMove);
      window.removeEventListener("pointerup", handleUp);
    };
  }, [dragState, viewMode, visibleDateKeys, displayOffset, serverOffset, onQuickUpdateSchedule]);

  // Keep selectedOccurrence synced if schedule refreshes.
  const activeSelectedSchedule = React.useMemo(() => {
    if (!selectedOccurrence) return null;
    return schedules.find((s) => s.id === selectedOccurrence.scheduleId) ?? null;
  }, [selectedOccurrence, schedules]);

  const gmtLabel = formatGMTOffset(displayOffset);
  const liveClockStr = `${String(nowParts.hour).padStart(2, "0")}:${String(nowParts.minute).padStart(2, "0")}`;
  const miniMonthTitle = new Intl.DateTimeFormat(locale, { year: "numeric", month: "long" }).format(
    new Date(Date.UTC(miniMonth.year, miniMonth.month - 1, 15)),
  );

  // Group occurrences by dateKey.
  const allDayByDate = React.useMemo(() => {
    const map = new Map<string, CalendarEventOccurrence[]>();
    for (const ev of occurrences) {
      if (!ev.allDay) continue;
      const list = map.get(ev.dateKey) ?? [];
      list.push(ev);
      map.set(ev.dateKey, list);
    }
    return map;
  }, [occurrences]);

  const timedByDate = React.useMemo(() => {
    const map = new Map<string, CalendarEventOccurrence[]>();
    for (const ev of occurrences) {
      if (ev.allDay) continue;
      const list = map.get(ev.dateKey) ?? [];
      list.push(ev);
      map.set(ev.dateKey, list);
    }
    return map;
  }, [occurrences]);

  const renderEventDetailCard = (item: TaskSchedule, occ: CalendarEventOccurrence) => {
    const style = STATUS_STYLE[item.status] ?? STATUS_STYLE.waiting;
    const durationMins = occ.allDay ? 0 : Math.max(0, occ.endMin - occ.startMin);
    const linkedTasks = item.task_ids.map((id) => ({ id, task: taskById.get(id) }));

    return (
      <div className="space-y-3 text-sm">
        {/* Top row: status badge + quick actions (Edit / Pause / Duplicate / Delete / Close) */}
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-xs font-medium text-muted-foreground">
            <span className={cn("size-2.5 rounded-full", style.dot)} />
            <span>{statusText(item)}</span>
          </div>
          <div className="flex items-center gap-0.5">
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              title={translate("schedule.edit")}
              aria-label={translate("schedule.edit")}
              onClick={() => {
                setSelectedOccurrence(null);
                onEdit(item);
              }}
            >
              <PencilIcon className="size-3.5" />
            </Button>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              title={item.enabled ? translate("schedule.pause") : translate("schedule.enable")}
              aria-label={item.enabled ? translate("schedule.pause") : translate("schedule.enable")}
              onClick={() => void onAction(item.id, item.enabled ? "pause" : "resume")}
            >
              {item.enabled ? <Pause className="size-3.5" /> : <Play className="size-3.5" />}
            </Button>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              title={translate("schedule.calendar.duplicate")}
              aria-label={translate("schedule.calendar.duplicate")}
              onClick={() => {
                setSelectedOccurrence(null);
                onDuplicate(item);
              }}
            >
              <CopyIcon className="size-3.5" />
            </Button>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              className="text-destructive hover:text-destructive"
              title={translate("schedule.delete")}
              aria-label={translate("schedule.delete")}
              onClick={() => {
                setSelectedOccurrence(null);
                void onDelete(item.id);
              }}
            >
              <Trash2 className="size-3.5" />
            </Button>
            <Button
              type="button"
              size="icon-xs"
              variant="ghost"
              aria-label={translate("schedule.cancel")}
              onClick={() => setSelectedOccurrence(null)}
            >
              <XIcon className="size-3.5" />
            </Button>
          </div>
        </div>

        {/* Title & Time range */}
        <div className="space-y-1">
          <div className="font-semibold text-base leading-snug">{item.name}</div>
          <div className="flex flex-wrap items-center gap-1.5 text-muted-foreground text-xs">
            <span>{formatDateValue(occ.dateKey)}</span>
            <span>·</span>
            <span className="font-mono">{occ.allDay ? windowLabel(item) : occ.displayTimeRange}</span>
            {durationMins > 0 ? (
              <Badge variant="secondary" className="h-4 px-1.5 font-normal text-[10px]">
                {formatDurationBadge(durationMins, translate)}
              </Badge>
            ) : null}
          </div>
          <div className="flex flex-wrap items-center gap-1.5 pt-0.5 text-muted-foreground text-[11px]">
            <ClockIcon className="size-3" />
            <span>{timezoneLabel(item)}</span>
            {item.proxy_mode && item.proxy_mode !== "inherit" ? (
              <Badge variant="outline" className="h-4 gap-1 px-1.5 font-mono text-[10px]">
                <RouteIcon className="size-2.5" />
                {formatProxyRouteSummary(
                  {
                    mode: item.proxy_mode,
                    proxy_pool_id: item.proxy_pool_id,
                    proxy_url: item.proxy_url,
                    effective_proxy: item.effective_proxy,
                  },
                  isEn,
                  proxyPool,
                )}
              </Badge>
            ) : null}
          </div>
          {item.remark ? <p className="pt-1 text-muted-foreground text-xs">{item.remark}</p> : null}
        </div>

        {/* Primary Run Now CTA button (matching screenshot's blue action button) */}
        <div className="flex items-center gap-2">
          <Button
            type="button"
            size="sm"
            className="h-8 rounded-full bg-blue-600 px-4 text-white hover:bg-blue-700"
            onClick={() => void onAction(item.id, "run")}
          >
            <Zap className="mr-1.5 size-3.5" />
            {translate("schedule.runNow")}
          </Button>
          <Button
            type="button"
            size="sm"
            variant="outline"
            className="h-8 rounded-full px-3 text-xs"
            onClick={() => {
              const next = !popoverTimelineOpen;
              setPopoverTimelineOpen(next);
              if (next) void onLoadTimeline(item.id);
            }}
          >
            <HistoryIcon className="mr-1 size-3.5" />
            {translate("schedule.calendar.timelineToggle")}
          </Button>
        </div>

        {/* Linked Tasks section (matching screenshot's guests list) */}
        <div className="space-y-1.5 border-t pt-2.5">
          <div className="flex items-center gap-1.5 text-muted-foreground text-xs font-medium">
            <ListChecksIcon className="size-3.5" />
            <span>
              {linkedTasks.length > 0
                ? translate("schedule.calendar.boundTasksCount", { count: linkedTasks.length })
                : translate("schedule.calendar.noBoundTasks")}
            </span>
          </div>
          {linkedTasks.length > 0 ? (
            <div className="max-h-36 space-y-1 overflow-auto pr-1">
              {linkedTasks.map(({ id, task }) => (
                <Link
                  key={id}
                  href={`/function/tasks/detail?id=${encodeURIComponent(String(id))}`}
                  className="flex items-center justify-between gap-2 rounded-md px-2 py-1 text-xs transition-colors hover:bg-muted"
                >
                  <span className="flex min-w-0 items-center gap-1.5">
                    <span
                      className={cn(
                        "size-2 shrink-0 rounded-full",
                        task?.status === "running"
                          ? "bg-emerald-500"
                          : task?.status === "done"
                            ? "bg-sky-500"
                            : task?.status === "failed"
                              ? "bg-rose-500"
                              : "bg-slate-400",
                      )}
                    />
                    <span className="truncate font-medium">
                      #{id} {task?.name?.trim() || task?.description || ""}
                    </span>
                  </span>
                  {task?.status ? (
                    <span className="shrink-0 text-[11px] text-muted-foreground">{task.status}</span>
                  ) : null}
                </Link>
              ))}
            </div>
          ) : null}
        </div>

        {/* Optional expandable timeline */}
        {popoverTimelineOpen ? (
          <div className="max-h-56 overflow-auto border-t pt-2">{renderTimeline(item.id)}</div>
        ) : null}
      </div>
    );
  };

  return (
    <div className="flex min-h-[calc(100vh-5rem)] flex-1 flex-col overflow-hidden rounded-xl border bg-background shadow-xs lg:flex-row">
      {/* Left Sidebar: Search + Mini Month Calendar + Status Filters + Up Next */}
      <aside className="flex w-full shrink-0 flex-col gap-4 border-b bg-muted/15 p-3.5 lg:w-64 lg:border-r lg:border-b-0">
        {/* Search */}
        <div className="relative">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => onQueryChange(e.target.value)}
            placeholder={translate("schedule.calendar.searchEvents")}
            className="h-8 rounded-full bg-background pl-8 text-xs shadow-none"
          />
        </div>

        {/* Mini Month Calendar */}
        <div className="space-y-2">
          <div className="flex items-center justify-between px-1">
            <span className="font-semibold text-xs">{miniMonthTitle}</span>
            <div className="flex items-center gap-0.5">
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={translate("schedule.calendar.prevMonth")}
                onClick={() => shiftMiniMonth(-1)}
              >
                <ChevronLeft className="size-3.5" />
              </Button>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={translate("schedule.calendar.nextMonth")}
                onClick={() => shiftMiniMonth(1)}
              >
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          </div>
          <div className="grid grid-cols-7 text-center text-[10px] font-medium text-muted-foreground">
            {[1, 2, 3, 4, 5, 6, 7].map((wd) => (
              <div key={wd} className="py-1">
                {translate(`schedule.calendar.weekdayShort.${wd}`)}
              </div>
            ))}
          </div>
          <div className="grid grid-cols-7 gap-y-0.5 text-center text-xs">
            {miniMonthKeys.map((dk) => {
              const p = parseDateKey(dk);
              const inMonth = p?.month === miniMonth.month;
              const isToday = dk === todayKey;
              const isSelected = dk === anchorDateKey;
              const hasDot = miniMonthDotDays.has(dk);
              return (
                <button
                  key={dk}
                  type="button"
                  onClick={() => {
                    setAnchorDateKey(dk);
                    if (viewMode === "list") setViewMode("week");
                  }}
                  className={cn(
                    "relative mx-auto flex size-7 flex-col items-center justify-center rounded-full text-[11px] transition-colors",
                    !inMonth && "text-muted-foreground/45",
                    isToday && "bg-blue-600 font-semibold text-white hover:bg-blue-700",
                    !isToday && isSelected && "bg-accent font-semibold text-foreground ring-1 ring-border",
                    !isToday && !isSelected && "hover:bg-accent/70",
                  )}
                >
                  <span>{p?.day}</span>
                  {hasDot ? (
                    <span
                      className={cn(
                        "absolute bottom-0.5 size-1 rounded-full",
                        isToday ? "bg-white/90" : "bg-blue-500/75",
                      )}
                    />
                  ) : null}
                </button>
              );
            })}
          </div>
        </div>

        {/* Status / Calendar Filters */}
        <div className="space-y-1.5 border-t pt-3">
          <div className="flex items-center justify-between px-1">
            <span className="font-medium text-muted-foreground text-[11px]">
              {translate("schedule.calendar.filters")}
            </span>
            <button
              type="button"
              className="text-[11px] text-muted-foreground hover:text-foreground"
              onClick={() =>
                setEnabledStatuses({
                  running: true,
                  waiting: true,
                  outside: true,
                  paused: true,
                  completed: true,
                  error: true,
                })
              }
            >
              {translate("schedule.calendar.selectAll")}
            </button>
          </div>
          <div className="space-y-1">
            {ALL_STATUSES.map((st) => {
              const style = STATUS_STYLE[st];
              const checked = enabledStatuses[st];
              return (
                <label
                  key={st}
                  className="flex cursor-pointer items-center justify-between gap-2 rounded-md px-1.5 py-1 text-xs hover:bg-accent/60"
                >
                  <span className="flex items-center gap-2">
                    <Checkbox
                      checked={checked}
                      onCheckedChange={(v) => setEnabledStatuses((prev) => ({ ...prev, [st]: v === true }))}
                    />
                    <span>{translate(`schedule.status.${st}`)}</span>
                  </span>
                  <span className="flex items-center gap-2 tabular-nums text-muted-foreground">
                    <span className={cn("size-2 rounded-full", style.dot)} />
                    <span className="w-5 text-right">{statusCounts[st]}</span>
                  </span>
                </label>
              );
            })}
          </div>
        </div>

        {/* Up Next */}
        <div className="space-y-2 border-t pt-3">
          <div className="px-1 font-medium text-muted-foreground text-[11px]">
            {translate("schedule.calendar.upNext")}
          </div>
          {upcomingItems.length === 0 ? (
            <div className="px-1 text-muted-foreground text-xs">{translate("schedule.calendar.noUpcoming")}</div>
          ) : (
            <div className="space-y-1.5">
              {upcomingItems.map(({ schedule, deltaMs, nextMs }) => {
                const style = STATUS_STYLE[schedule.status] ?? STATUS_STYLE.waiting;
                const nextZoned = toZonedParts(nextMs, displayOffset);
                return (
                  <button
                    key={schedule.id}
                    type="button"
                    onClick={() => {
                      setAnchorDateKey(nextZoned.dateKey);
                      if (viewMode === "list") setViewMode("week");
                      const matchingOcc = occurrences.find((o) => o.scheduleId === schedule.id) ?? {
                        id: `${schedule.id}:${nextZoned.dateKey}:upnext`,
                        scheduleId: schedule.id,
                        schedule,
                        dateKey: nextZoned.dateKey,
                        startMin: 0,
                        endMin: 60,
                        allDay: !schedule.end_time,
                        displayTimeRange: `${schedule.start_time.slice(0, 5)}${schedule.end_time ? ` - ${schedule.end_time.slice(0, 5)}` : ""}`,
                      };
                      setPopoverTimelineOpen(false);
                      setSelectedOccurrence(matchingOcc);
                    }}
                    className="flex w-full items-start justify-between gap-2 rounded-md px-1.5 py-1 text-left transition-colors hover:bg-accent/70"
                  >
                    <div className="flex min-w-0 items-start gap-2">
                      <span className={cn("mt-1.5 size-2 shrink-0 rounded-full", style.dot)} />
                      <div className="min-w-0">
                        <div className="truncate font-medium text-xs">{schedule.name}</div>
                        <div className="truncate font-mono text-[11px] text-muted-foreground">
                          {schedule.start_time.slice(0, 5)}
                          {schedule.end_time ? ` - ${schedule.end_time.slice(0, 5)}` : ""}
                        </div>
                      </div>
                    </div>
                    <span className="shrink-0 whitespace-nowrap text-[11px] text-muted-foreground">
                      {formatCountdown(deltaMs, schedule.status)}
                    </span>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </aside>

      {/* Main Right Area */}
      <div className="flex min-w-0 flex-1 flex-col">
        {/* Top Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-background px-4 py-2.5">
          {/* Left: Today + arrows + period title */}
          <div className="flex items-center gap-2">
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="h-8 rounded-md px-3 text-xs font-medium"
              onClick={() => setAnchorDateKey(todayKey)}
            >
              {translate("schedule.calendar.today")}
            </Button>
            <div className="flex items-center">
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label={translate("schedule.calendar.prevPeriod")}
                onClick={() => navigatePeriod(-1)}
              >
                <ChevronLeft className="size-4" />
              </Button>
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                aria-label={translate("schedule.calendar.nextPeriod")}
                onClick={() => navigatePeriod(1)}
              >
                <ChevronRight className="size-4" />
              </Button>
            </div>
            <h2 className="font-semibold text-base tracking-tight">{headerRangeLabel}</h2>
          </div>

          {/* Right: Server clock & TZ switcher + manual date picker + view switcher + New button */}
          <div className="flex flex-wrap items-center gap-2">
            {/* Server time & timezone switcher */}
            <div className="flex items-center gap-1.5 rounded-full border bg-muted/30 px-2.5 py-0.5 text-xs">
              <ClockIcon className="size-3.5 text-muted-foreground" />
              <span className="font-mono font-medium tabular-nums">{liveClockStr}</span>
              <Select value={clockMode} onValueChange={(v) => setClockMode(v as CalendarClockMode)}>
                <SelectTrigger
                  aria-label={translate("schedule.calendar.clockMode")}
                  className="h-6 border-0 bg-transparent px-1 text-xs shadow-none focus:ring-0"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="server">
                    {translate("schedule.calendar.clockServer")} ({formatGMTOffset(serverOffset)})
                  </SelectItem>
                  <SelectItem value="beijing">{translate("schedule.calendar.clockBeijing")}</SelectItem>
                  <SelectItem value="local">
                    {translate("schedule.calendar.clockLocal")} ({formatGMTOffset(-new Date().getTimezoneOffset())})
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>

            {/* Manual date jump */}
            <Popover>
              <PopoverTrigger asChild>
                <Button
                  type="button"
                  size="icon-sm"
                  variant="outline"
                  className="h-8 w-8 rounded-full"
                  title={translate("schedule.calendar.jumpDate")}
                  aria-label={translate("schedule.calendar.jumpDate")}
                >
                  <CalendarIcon className="size-3.5" />
                </Button>
              </PopoverTrigger>
              <PopoverContent align="end" className="w-56 space-y-2 p-3">
                <div className="font-medium text-xs">{translate("schedule.calendar.jumpDate")}</div>
                <Input
                  type="date"
                  value={anchorDateKey}
                  onChange={(e) => {
                    if (e.target.value) setAnchorDateKey(e.target.value);
                  }}
                  className="h-8 font-mono text-xs"
                />
              </PopoverContent>
            </Popover>

            {/* View mode segmented control */}
            <div className="flex items-center rounded-full border bg-muted/40 p-0.5 text-xs">
              {(["day", "week", "month", "list"] as CalendarViewMode[]).map((mode) => (
                <button
                  key={mode}
                  type="button"
                  onClick={() => setViewMode(mode)}
                  className={cn(
                    "rounded-full px-3 py-1 font-medium transition-colors",
                    viewMode === mode
                      ? "bg-background text-foreground shadow-xs"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {translate(`schedule.calendar.view.${mode}`)}
                </button>
              ))}
            </div>

            {/* Primary New Schedule button */}
            <Button
              type="button"
              size="sm"
              className="h-8 rounded-full bg-blue-600 px-3.5 text-xs text-white hover:bg-blue-700"
              onClick={onCreateNew}
            >
              <Plus className="mr-1 size-3.5" />
              {translate("schedule.create")}
            </Button>
          </div>
        </div>

        {/* Main Content Body */}
        {viewMode === "list" ? (
          <div className="flex-1 overflow-auto p-4">{listViewContent}</div>
        ) : viewMode === "month" ? (
          /* Month Grid View */
          <div className="flex flex-1 flex-col overflow-auto">
            <div className="grid grid-cols-7 border-b bg-muted/20 text-center text-xs font-medium text-muted-foreground">
              {[1, 2, 3, 4, 5, 6, 7].map((wd) => (
                <div key={wd} className="border-r py-2 last:border-r-0">
                  {translate(`schedule.weekday.${wd}`)}
                </div>
              ))}
            </div>
            <div className="grid flex-1 grid-cols-7 grid-rows-6">
              {visibleDateKeys.map((dk) => {
                const p = parseDateKey(dk);
                const inMonth = p?.month === anchorParts.month;
                const isToday = dk === todayKey;
                const dayEvents = occurrences.filter((o) => o.dateKey === dk);
                return (
                  <div
                    key={dk}
                    onClick={() => onCreateAtSlot(dk, 9 * 60, 10 * 60)}
                    className={cn(
                      "flex min-h-24 cursor-pointer flex-col gap-1 border-r border-b p-1.5 transition-colors hover:bg-muted/20",
                      !inMonth && "bg-muted/15 text-muted-foreground",
                    )}
                  >
                    <div className="flex items-center justify-between">
                      <button
                        type="button"
                        onClick={(e) => {
                          e.stopPropagation();
                          setAnchorDateKey(dk);
                          setViewMode("day");
                        }}
                        className={cn(
                          "flex size-6 items-center justify-center rounded-full text-xs font-medium",
                          isToday ? "bg-blue-600 text-white" : "hover:bg-accent",
                        )}
                      >
                        {p?.day}
                      </button>
                    </div>
                    <div className="space-y-1">
                      {dayEvents.slice(0, 3).map((ev) => {
                        const st = STATUS_STYLE[ev.schedule.status] ?? STATUS_STYLE.waiting;
                        return (
                          <button
                            key={ev.id}
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              setPopoverTimelineOpen(false);
                              setSelectedOccurrence(ev);
                            }}
                            className={cn(
                              "flex w-full items-center gap-1 truncate rounded border px-1.5 py-0.5 text-left text-[11px] font-medium",
                              st.card,
                            )}
                          >
                            <span className={cn("size-1.5 shrink-0 rounded-full", st.dot)} />
                            <span className="truncate">{ev.schedule.name}</span>
                            <span className="ml-auto shrink-0 font-mono text-[10px] opacity-75">
                              {ev.schedule.start_time.slice(0, 5)}
                            </span>
                          </button>
                        );
                      })}
                      {dayEvents.length > 3 ? (
                        <button
                          type="button"
                          onClick={(e) => {
                            e.stopPropagation();
                            setAnchorDateKey(dk);
                            setViewMode("day");
                          }}
                          className="px-1 text-[11px] font-medium text-muted-foreground hover:text-foreground"
                        >
                          {translate("schedule.calendar.moreEvents", { count: dayEvents.length - 3 })}
                        </button>
                      ) : null}
                    </div>
                  </div>
                );
              })}
            </div>
          </div>
        ) : (
          /* Week & Day Time Grid View */
          <div className="flex min-h-0 flex-1 flex-col">
            {/* Sticky Day Column Headers */}
            <div className="grid shrink-0 border-b bg-background" style={{ gridTemplateColumns: `64px repeat(${visibleDateKeys.length}, minmax(0, 1fr))` }}>
              <div className="flex items-end justify-end border-r px-2 py-2 font-mono text-[10px] text-muted-foreground">
                {gmtLabel}
              </div>
              {visibleDateKeys.map((dk) => {
                const p = parseDateKey(dk);
                const isToday = dk === todayKey;
                const d = p ? new Date(Date.UTC(p.year, p.month - 1, p.day)) : new Date();
                const wdShort = new Intl.DateTimeFormat(locale, { weekday: "short", timeZone: "UTC" }).format(d);
                return (
                  <div
                    key={dk}
                    className="flex items-center justify-center gap-1.5 border-r py-2.5 text-sm last:border-r-0"
                  >
                    <span className={cn("text-xs", isToday ? "font-semibold text-blue-600" : "text-muted-foreground")}>
                      {wdShort}
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setAnchorDateKey(dk);
                        if (viewMode === "week") setViewMode("day");
                      }}
                      className={cn(
                        "flex size-7 items-center justify-center rounded-full text-sm font-semibold transition-colors",
                        isToday ? "bg-blue-600 text-white" : "hover:bg-accent",
                      )}
                    >
                      {p?.day}
                    </button>
                  </div>
                );
              })}
            </div>

            {/* All-day / Continuous strip */}
            <div
              className="grid shrink-0 border-b bg-muted/10"
              style={{ gridTemplateColumns: `64px repeat(${visibleDateKeys.length}, minmax(0, 1fr))` }}
            >
              <div className="flex items-center justify-end border-r px-2 py-1.5 text-[10px] text-muted-foreground">
                {translate("schedule.calendar.allDay")}
              </div>
              {visibleDateKeys.map((dk) => {
                const pills = allDayByDate.get(dk) ?? [];
                return (
                  <div key={dk} className="min-h-8 space-y-1 border-r p-1 last:border-r-0">
                    {pills.map((ev) => {
                      const st = STATUS_STYLE[ev.schedule.status] ?? STATUS_STYLE.waiting;
                      return (
                        <button
                          key={ev.id}
                          type="button"
                          onClick={() => {
                            setPopoverTimelineOpen(false);
                            setSelectedOccurrence(ev);
                          }}
                          className={cn(
                            "flex w-full items-center justify-between gap-1 truncate rounded border px-1.5 py-0.5 text-left text-[11px] font-medium",
                            st.card,
                            selectedOccurrence?.id === ev.id && st.cardSelected,
                          )}
                        >
                          <span className="truncate">{ev.schedule.name}</span>
                          <span className="shrink-0 font-mono text-[10px] opacity-75">{ev.displayTimeRange}</span>
                        </button>
                      );
                    })}
                  </div>
                );
              })}
            </div>

            {/* Scrollable 24-hour Grid */}
            <div ref={gridBodyRef} className="relative flex-1 overflow-y-auto">
              <div
                className="relative grid"
                style={{
                  height: `${24 * HOUR_HEIGHT}px`,
                  gridTemplateColumns: `64px minmax(0, 1fr)`,
                }}
              >
                {/* Left Time Gutter */}
                <div className="relative border-r bg-background/60 select-none">
                  {Array.from({ length: 24 }, (_, hour) => (
                    <div
                      key={hour}
                      className="relative pr-2 text-right font-mono text-[10px] text-muted-foreground"
                      style={{ height: `${HOUR_HEIGHT}px` }}
                    >
                      {hour > 0 ? (
                        <span className="relative -top-2">{formatHourGutter(hour, isEn)}</span>
                      ) : null}
                    </div>
                  ))}
                  {/* Red Current-Time Pill on Gutter (matching screenshot's 1:10 red pill) */}
                  {visibleDateKeys.includes(todayKey) ? (
                    <div
                      className="pointer-events-none absolute right-1 z-20 -translate-y-1/2 rounded-full bg-rose-500 px-1.5 py-0.5 font-mono text-[10px] font-semibold text-white shadow-xs"
                      style={{ top: `${(nowMinutes / 60) * HOUR_HEIGHT}px` }}
                    >
                      {liveClockStr}
                    </div>
                  ) : null}
                </div>

                {/* Day Columns */}
                <div
                  ref={dayColumnsRef}
                  className="relative grid"
                  style={{ gridTemplateColumns: `repeat(${visibleDateKeys.length}, minmax(0, 1fr))` }}
                >
                  {visibleDateKeys.map((dk, colIdx) => {
                    const isToday = dk === todayKey;
                    const dayTimed = timedByDate.get(dk) ?? [];
                    const positioned = layoutDayTimedEvents(dayTimed);

                    return (
                      <div key={dk} className="relative border-r last:border-r-0">
                        {/* Hourly clickable background slots */}
                        {Array.from({ length: 24 }, (_, hour) => (
                          <div
                            key={hour}
                            onClick={() => onCreateAtSlot(dk, hour * 60, Math.min(1440, (hour + 1) * 60))}
                            className="cursor-crosshair border-b border-border/50 transition-colors hover:bg-blue-50/40 dark:hover:bg-blue-950/20"
                            style={{ height: `${HOUR_HEIGHT}px` }}
                          />
                        ))}

                        {/* Red Current-Time Line with Leading Dot on Today */}
                        {isToday ? (
                          <div
                            className="pointer-events-none absolute inset-x-0 z-20 flex items-center"
                            style={{ top: `${(nowMinutes / 60) * HOUR_HEIGHT}px` }}
                          >
                            <span className="-ml-1.5 size-2.5 rounded-full bg-rose-500" />
                            <div className="h-[2px] flex-1 bg-rose-500" />
                          </div>
                        ) : null}

                        {/* Timed Event Blocks */}
                        {positioned.map((ev) => {
                          const isBeingDragged = dragState?.occurrence.id === ev.id;
                          if (isBeingDragged && dragState.previewDateKey !== dk) {
                            return null;
                          }
                          const startM = isBeingDragged ? dragState.previewStartMin : ev.startMin;
                          const endM = isBeingDragged ? dragState.previewEndMin : ev.endMin;
                          const topPx = (startM / 60) * HOUR_HEIGHT;
                          const heightPx = Math.max(22, ((endM - startM) / 60) * HOUR_HEIGHT - 2);
                          const widthPct = 100 / ev.colCount;
                          const leftPct = ev.col * widthPct;
                          const st = STATUS_STYLE[ev.schedule.status] ?? STATUS_STYLE.waiting;
                          const canDrag = !ev.isContinuedFromPrev && !ev.isContinuesToNext;

                          return (
                            <div
                              key={ev.id}
                              onPointerDown={(e) => {
                                if (e.button !== 0) return;
                                e.stopPropagation();
                                if (!canDrag) {
                                  setPopoverTimelineOpen(false);
                                  setSelectedOccurrence(ev);
                                  return;
                                }
                                setDragState({
                                  occurrence: ev,
                                  mode: "move",
                                  originClientX: e.clientX,
                                  originClientY: e.clientY,
                                  originDayIndex: colIdx,
                                  previewDateKey: dk,
                                  previewStartMin: ev.startMin,
                                  previewEndMin: ev.endMin,
                                  moved: false,
                                });
                              }}
                              title={`${ev.schedule.name} · ${ev.displayTimeRange}`}
                              style={{
                                top: `${topPx}px`,
                                height: `${heightPx}px`,
                                left: `calc(${leftPct}% + 2px)`,
                                width: `calc(${widthPct}% - 4px)`,
                              }}
                              className={cn(
                                "group absolute z-10 flex select-none flex-col overflow-hidden rounded-md border px-2 py-1 text-left shadow-[0_1px_2px_rgba(0,0,0,0.04)] transition-shadow",
                                st.card,
                                selectedOccurrence?.id === ev.id && st.cardSelected,
                                isBeingDragged && "z-30 shadow-lg opacity-95",
                                canDrag ? "cursor-grab active:cursor-grabbing" : "cursor-pointer",
                              )}
                            >
                              <div className="truncate font-semibold text-xs leading-tight">{ev.schedule.name}</div>
                              {heightPx >= 34 ? (
                                <div className="truncate font-mono text-[10px] opacity-80">
                                  {isBeingDragged
                                    ? `${formatMinutesAsClock(startM)} - ${formatMinutesAsClock(endM)}`
                                    : ev.displayTimeRange}
                                </div>
                              ) : null}
                              {heightPx >= 56 && ev.schedule.task_ids.length > 0 ? (
                                <div className="mt-auto truncate text-[10px] opacity-75">
                                  {ev.schedule.task_ids.map((id) => `#${id}`).join(", ")}
                                </div>
                              ) : null}

                              {/* Bottom resize handle (matching Image #1 vertical resize cursor) */}
                              {canDrag ? (
                                <div
                                  onPointerDown={(e) => {
                                    if (e.button !== 0) return;
                                    e.stopPropagation();
                                    setDragState({
                                      occurrence: ev,
                                      mode: "resize",
                                      originClientX: e.clientX,
                                      originClientY: e.clientY,
                                      originDayIndex: colIdx,
                                      previewDateKey: dk,
                                      previewStartMin: ev.startMin,
                                      previewEndMin: ev.endMin,
                                      moved: false,
                                    });
                                  }}
                                  className="absolute inset-x-1 bottom-0 flex h-2 cursor-ns-resize items-center justify-center opacity-0 transition-opacity group-hover:opacity-100"
                                >
                                  <span className="h-0.5 w-6 rounded-full bg-current opacity-40" />
                                </div>
                              ) : null}
                            </div>
                          );
                        })}

                        {/* Render drag ghost when dragged into another column */}
                        {dragState &&
                        dragState.mode === "move" &&
                        dragState.previewDateKey === dk &&
                        dragState.occurrence.dateKey !== dk ? (
                          <div
                            style={{
                              top: `${(dragState.previewStartMin / 60) * HOUR_HEIGHT}px`,
                              height: `${Math.max(22, ((dragState.previewEndMin - dragState.previewStartMin) / 60) * HOUR_HEIGHT - 2)}px`,
                            }}
                            className={cn(
                              "pointer-events-none absolute inset-x-1 z-30 overflow-hidden rounded-md border px-2 py-1 shadow-lg",
                              (STATUS_STYLE[dragState.occurrence.schedule.status] ?? STATUS_STYLE.waiting).card,
                            )}
                          >
                            <div className="truncate font-semibold text-xs leading-tight">
                              {dragState.occurrence.schedule.name}
                            </div>
                            <div className="font-mono text-[10px] opacity-80">
                              {formatMinutesAsClock(dragState.previewStartMin)} -{" "}
                              {formatMinutesAsClock(dragState.previewEndMin)}
                            </div>
                          </div>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              </div>
            </div>
          </div>
        )}
      </div>

      {/* Floating Event Detail Card Modal / Popover (matching Image #2) */}
      {selectedOccurrence && activeSelectedSchedule ? (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/20 p-4 backdrop-blur-[1px]"
          onClick={() => setSelectedOccurrence(null)}
        >
          <div
            className="w-full max-w-md rounded-2xl border bg-popover p-4 text-popover-foreground shadow-xl"
            onClick={(e) => e.stopPropagation()}
          >
            {renderEventDetailCard(activeSelectedSchedule, selectedOccurrence)}
          </div>
        </div>
      ) : null}
    </div>
  );
}
