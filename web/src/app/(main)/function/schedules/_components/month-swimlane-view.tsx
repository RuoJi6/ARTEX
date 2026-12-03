"use client";

import * as React from "react";

import Link from "next/link";

import {
  ChevronDownIcon,
  ChevronRightIcon,
  HistoryIcon,
  ListChecksIcon,
  PauseIcon,
  PencilIcon,
  PlayIcon,
  PlusIcon,
  RouteIcon,
  ZapIcon,
} from "lucide-react";

import { formatProxyRouteSummary } from "@/components/proxy-route-selector";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import {
  type CalendarEventOccurrence,
  makeDateKey,
  parseClockMinutes,
  parseDateKey,
  weekdayOfDateKey,
} from "@/lib/schedule-calendar";
import { scheduleDisplay } from "@/lib/schedule-display";
import type { ProxyPoolEntry, Task, TaskSchedule } from "@/lib/types";
import { cn } from "@/lib/utils";

interface StatusVisual {
  dot: string;
  accent: string;
  bar: string;
  barOnce: string;
  barSelected: string;
  pill: string;
}

const LANE_STATUS_VISUAL: Record<TaskSchedule["status"], StatusVisual> = {
  running: {
    dot: "bg-emerald-500",
    accent: "bg-emerald-500",
    bar: "bg-emerald-500/16 border-emerald-500/35 text-emerald-950 dark:bg-emerald-500/22 dark:border-emerald-400/40 dark:text-emerald-100",
    barOnce: "bg-emerald-500/90 border-emerald-600 text-white dark:bg-emerald-600 dark:border-emerald-400",
    barSelected: "ring-2 ring-emerald-500 ring-offset-1 ring-offset-background",
    pill: "border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-300",
  },
  waiting: {
    dot: "bg-blue-500",
    accent: "bg-blue-500",
    bar: "bg-blue-500/12 border-blue-500/30 text-blue-950 dark:bg-blue-500/20 dark:border-blue-400/35 dark:text-blue-100",
    barOnce: "bg-indigo-500/90 border-indigo-600 text-white dark:bg-indigo-600 dark:border-indigo-400",
    barSelected: "ring-2 ring-blue-500 ring-offset-1 ring-offset-background",
    pill: "border-blue-200 bg-blue-50 text-blue-700 dark:border-blue-800 dark:bg-blue-950/50 dark:text-blue-300",
  },
  outside: {
    dot: "bg-orange-500",
    accent: "bg-orange-500",
    bar: "bg-orange-500/14 border-orange-500/35 text-orange-950 dark:bg-orange-500/20 dark:border-orange-400/40 dark:text-orange-100",
    barOnce: "bg-orange-500/90 border-orange-600 text-white dark:bg-orange-600 dark:border-orange-400",
    barSelected: "ring-2 ring-orange-500 ring-offset-1 ring-offset-background",
    pill: "border-orange-200 bg-orange-50 text-orange-700 dark:border-orange-800 dark:bg-orange-950/50 dark:text-orange-300",
  },
  completed: {
    dot: "bg-sky-500",
    accent: "bg-sky-500",
    bar: "bg-sky-500/14 border-sky-500/30 text-sky-950 dark:bg-sky-500/20 dark:border-sky-400/35 dark:text-sky-100",
    barOnce: "bg-sky-600/90 border-sky-700 text-white dark:bg-sky-600 dark:border-sky-400",
    barSelected: "ring-2 ring-sky-500 ring-offset-1 ring-offset-background",
    pill: "border-sky-200 bg-sky-50 text-sky-700 dark:border-sky-800 dark:bg-sky-950/50 dark:text-sky-300",
  },
  paused: {
    dot: "bg-slate-400",
    accent: "bg-slate-400",
    bar: "bg-slate-400/15 border-slate-400/35 text-slate-700 dark:bg-slate-500/20 dark:border-slate-500/40 dark:text-slate-300",
    barOnce: "bg-slate-500/80 border-slate-600 text-white",
    barSelected: "ring-2 ring-slate-400 ring-offset-1 ring-offset-background",
    pill: "border-slate-200 bg-slate-100 text-slate-700 dark:border-slate-700 dark:bg-slate-800 dark:text-slate-300",
  },
  error: {
    dot: "bg-rose-500",
    accent: "bg-rose-500",
    bar: "bg-rose-500/16 border-rose-500/40 text-rose-950 dark:bg-rose-500/24 dark:border-rose-400/45 dark:text-rose-100",
    barOnce: "bg-rose-600/90 border-rose-700 text-white dark:bg-rose-600 dark:border-rose-400",
    barSelected: "ring-2 ring-rose-500 ring-offset-1 ring-offset-background",
    pill: "border-rose-200 bg-rose-50 text-rose-700 dark:border-rose-800 dark:bg-rose-950/50 dark:text-rose-300",
  },
};

const STATUS_SORT_RANK: Record<TaskSchedule["status"], number> = {
  running: 0,
  error: 1,
  waiting: 2,
  outside: 3,
  completed: 4,
  paused: 5,
};

type MonthLaneSortMode = "time" | "priority";

const MONTH_SORT_STORAGE_KEY = "artex.schedules.monthSortMode";
const LANE_ROW_HEIGHT = 46;
const INACTIVE_HEADER_HEIGHT = 30;
const EXPANDED_CARD_WIDTH = 320;

interface ExpandedLaneCardState {
  scheduleId: number;
  anchorLeft: number;
  openAbove: boolean;
}

interface LanePullDragState {
  scheduleId: number;
  originY: number;
  deltaY: number;
  wasExpanded: boolean;
  anchorLeft: number;
  openAbove: boolean;
}

export interface MonthSlideBinding {
  containerRef: React.RefObject<HTMLDivElement | null>;
  viewportRef: React.MutableRefObject<HTMLDivElement | null>;
  headerTrackRef: React.RefObject<HTMLDivElement | null>;
  gridTrackRef: React.RefObject<HTMLDivElement | null>;
  onPointerDown: (e: React.PointerEvent<HTMLDivElement>) => void;
  onClickCapture: (e: React.MouseEvent<HTMLDivElement>) => void;
}

interface SwimlaneSpan {
  key: string;
  startIdx: number;
  spanDays: number;
  occurrences: CalendarEventOccurrence[];
  startDateKey: string;
  endDateKey: string;
  overnight: boolean;
  continuesBeforeTrack: boolean;
  continuesAfterTrack: boolean;
}

interface SwimlaneRowData {
  schedule: TaskSchedule;
  spans: SwimlaneSpan[];
  visibleDayCount: number;
  firstVisibleOccurrence: CalendarEventOccurrence | null;
}

function cadenceKey(schedule: TaskSchedule): string {
  if (schedule.schedule_type === "once") return "schedule.month.cadenceOnce";
  const wds = [...new Set(schedule.weekdays)].sort((a, b) => a - b);
  if (wds.length === 7) return "schedule.month.cadenceDaily";
  if (wds.length === 5 && wds[0] === 1 && wds[4] === 5) return "schedule.month.cadenceWeekdays";
  if (wds.length === 2 && wds[0] === 6 && wds[1] === 7) return "schedule.month.cadenceWeekends";
  return "schedule.month.cadenceWeekly";
}

function formatScheduleWindow(schedule: TaskSchedule): string {
  const start = schedule.start_time.slice(0, 5);
  if (!schedule.end_time) return `${start} →`;
  return `${start}–${schedule.end_time.slice(0, 5)}`;
}

function scheduleStartMinutes(schedule: TaskSchedule): number {
  return parseClockMinutes(schedule.start_time) ?? 0;
}

function scheduleEndMinutes(schedule: TaskSchedule): number {
  const end = parseClockMinutes(schedule.end_time);
  if (end === null) return Number.MAX_SAFE_INTEGER;
  const start = scheduleStartMinutes(schedule);
  return end <= start ? end + 1440 : end;
}

function buildRowSpans(
  schedule: TaskSchedule,
  scheduleOccs: CalendarEventOccurrence[],
  dayIndexByKey: Map<string, number>,
  trackDateKeys: string[],
  visibleStartIdx: number,
  visibleEndIdx: number,
): {
  spans: SwimlaneSpan[];
  visibleDayCount: number;
  firstVisibleOccurrence: CalendarEventOccurrence | null;
  activeIndices: number[];
} {
  if (scheduleOccs.length === 0) {
    return { spans: [], visibleDayCount: 0, firstVisibleOccurrence: null, activeIndices: [] };
  }

  const isMultiDayOnce =
    schedule.schedule_type === "once" &&
    Boolean(schedule.run_date && schedule.end_date && schedule.end_date > schedule.run_date);

  // Pick primary occurrence per day index along the entire sliding track.
  const occByDay = new Map<number, CalendarEventOccurrence>();
  for (const occ of scheduleOccs) {
    const idx = dayIndexByKey.get(occ.dateKey);
    if (idx === undefined) continue;
    // Skip pure overnight continuation spill on day D+1 for non-multiday schedules so Wed-Fri overnight stays Wed-Fri.
    if (!isMultiDayOnce && occ.isContinuedFromPrev && idx > 0) continue;
    const prev = occByDay.get(idx);
    if (!prev || (prev.isContinuedFromPrev && !occ.isContinuedFromPrev)) {
      occByDay.set(idx, occ);
    }
  }

  const sortedIndices = [...occByDay.keys()].sort((a, b) => a - b);
  const spans: SwimlaneSpan[] = [];
  let visibleDayCount = 0;
  let firstVisibleOccurrence: CalendarEventOccurrence | null = null;

  let i = 0;
  while (i < sortedIndices.length) {
    const startIdx = sortedIndices[i];
    let endIdx = startIdx;
    const spanOccs: CalendarEventOccurrence[] = [];
    const first = occByDay.get(startIdx);
    if (first) spanOccs.push(first);

    // Merge consecutive active days into one clean horizontal timeline bar (e.g., Mon-Fri, Wed-Fri, Sat-Sun, multi-day once).
    while (i + 1 < sortedIndices.length && sortedIndices[i + 1] === endIdx + 1) {
      i++;
      endIdx = sortedIndices[i];
      const next = occByDay.get(endIdx);
      if (next) spanOccs.push(next);
    }

    if (spanOccs.length > 0) {
      for (let d = startIdx; d <= endIdx; d++) {
        if (d >= visibleStartIdx && d < visibleEndIdx) {
          visibleDayCount++;
          if (!firstVisibleOccurrence) {
            firstVisibleOccurrence = occByDay.get(d) ?? null;
          }
        }
      }
      const lastOcc = spanOccs[spanOccs.length - 1];
      spans.push({
        key: `${schedule.id}:span:${trackDateKeys[startIdx]}:${endIdx - startIdx + 1}`,
        startIdx,
        spanDays: endIdx - startIdx + 1,
        occurrences: spanOccs,
        startDateKey: trackDateKeys[startIdx],
        endDateKey: trackDateKeys[endIdx],
        overnight: !isMultiDayOnce && Boolean(lastOcc.isContinuesToNext && !lastOcc.allDay),
        continuesBeforeTrack: Boolean(startIdx === 0 && spanOccs[0].isContinuedFromPrev),
        continuesAfterTrack: Boolean(endIdx === trackDateKeys.length - 1 && lastOcc.isContinuesToNext),
      });
    }
    i++;
  }

  return {
    spans,
    visibleDayCount,
    firstVisibleOccurrence: firstVisibleOccurrence ?? spans[0]?.occurrences[0] ?? null,
    activeIndices: sortedIndices,
  };
}

export function MonthSwimlaneView({
  slide,
  trackDateKeys,
  visibleStartIdx,
  visibleCount,
  dominantMonth,
  monthShortFmt,
  todayKey,
  anchorDateKey,
  schedules,
  occurrences,
  taskById,
  proxyPool,
  selectedOccurrenceId,
  onSelectOccurrence,
  onSelectDay,
  onCreateAtSlot,
  onEdit,
  onAction,
}: {
  slide: MonthSlideBinding;
  trackDateKeys: string[];
  visibleStartIdx: number;
  visibleCount: number;
  dominantMonth: { year: number; month: number };
  monthShortFmt: Intl.DateTimeFormat;
  todayKey: string;
  anchorDateKey: string;
  schedules: TaskSchedule[];
  occurrences: CalendarEventOccurrence[];
  taskById: Map<number, Task>;
  proxyPool: ProxyPoolEntry[];
  selectedOccurrenceId: string | null;
  onSelectOccurrence: (occ: CalendarEventOccurrence) => void;
  onSelectDay: (dateKey: string) => void;
  onCreateAtSlot: (dateKey: string, startMin: number, endMin: number) => void;
  onEdit: (item: TaskSchedule) => void;
  onAction: (id: number, type: "pause" | "resume" | "run") => Promise<void>;
}) {
  const { t: translate, i18n, isEn } = useLiveTranslation();
  const { statusText, timezoneLabel, windowLabel } = scheduleDisplay(translate, i18n.resolvedLanguage ?? "zh-CN");
  const [sortMode, setSortMode] = React.useState<MonthLaneSortMode>("time");
  const [showInactive, setShowInactive] = React.useState(false);
  const [expandedCard, setExpandedCard] = React.useState<ExpandedLaneCardState | null>(null);
  const [pullDrag, setPullDrag] = React.useState<LanePullDragState | null>(null);
  const bodyScrollRef = React.useRef<HTMLDivElement | null>(null);

  React.useEffect(() => {
    if (!pullDrag) return;
    const handleMove = (e: PointerEvent) => {
      const dy = e.clientY - pullDrag.originY;
      setPullDrag((prev) => (prev ? { ...prev, deltaY: dy } : null));
    };
    const handleUp = (e: PointerEvent) => {
      const dy = e.clientY - pullDrag.originY;
      const { scheduleId, wasExpanded, anchorLeft, openAbove } = pullDrag;
      setPullDrag(null);
      if (Math.abs(dy) < 6) {
        setExpandedCard((prev) => (prev?.scheduleId === scheduleId ? null : { scheduleId, anchorLeft, openAbove }));
        return;
      }
      if (!wasExpanded && dy >= 24) {
        setExpandedCard({ scheduleId, anchorLeft, openAbove });
      } else if (wasExpanded && dy <= -24) {
        setExpandedCard(null);
      }
    };
    window.addEventListener("pointermove", handleMove);
    window.addEventListener("pointerup", handleUp, { once: true });
    window.addEventListener("pointercancel", handleUp, { once: true });
    return () => {
      window.removeEventListener("pointermove", handleMove);
      window.removeEventListener("pointerup", handleUp);
      window.removeEventListener("pointercancel", handleUp);
    };
  }, [pullDrag]);

  React.useEffect(() => {
    if (!expandedCard) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setExpandedCard(null);
      }
    };
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-month-expand-card="true"], [data-month-expand-handle="true"]')) return;
      setExpandedCard(null);
    };
    window.addEventListener("keydown", onKeyDown);
    window.addEventListener("pointerdown", onPointerDown);
    return () => {
      window.removeEventListener("keydown", onKeyDown);
      window.removeEventListener("pointerdown", onPointerDown);
    };
  }, [expandedCard]);
  React.useEffect(() => {
    try {
      const saved = window.localStorage.getItem(MONTH_SORT_STORAGE_KEY);
      if (saved === "time" || saved === "priority") {
        setSortMode(saved);
      }
    } catch {
      // ignore storage errors
    }
  }, []);

  const changeSortMode = React.useCallback((next: MonthLaneSortMode) => {
    setSortMode(next);
    try {
      window.localStorage.setItem(MONTH_SORT_STORAGE_KEY, next);
    } catch {
      // ignore storage errors
    }
  }, []);
  const [hoveredInfo, setHoveredInfo] = React.useState<{
    schedule: TaskSchedule;
    occ: CalendarEventOccurrence;
    span: SwimlaneSpan;
  } | null>(null);

  const totalCols = trackDateKeys.length;
  const visibleEndIdx = visibleStartIdx + visibleCount;

  const trackDays = React.useMemo(
    () =>
      trackDateKeys.map((dateKey, idx) => {
        const p = parseDateKey(dateKey);
        const weekday = weekdayOfDateKey(dateKey);
        const day = p ? p.day : 1;
        const inDominantMonth = p?.year === dominantMonth.year && p?.month === dominantMonth.month;
        const shortMonth = day === 1 && p ? monthShortFmt.format(new Date(Date.UTC(p.year, p.month - 1, 15))) : "";
        return {
          idx,
          day,
          dateKey,
          weekday,
          isWeekend: weekday === 6 || weekday === 7,
          isToday: dateKey === todayKey,
          isAnchor: dateKey === anchorDateKey,
          isMonthStart: day === 1,
          inDominantMonth,
          shortMonth,
        };
      }),
    [trackDateKeys, dominantMonth.year, dominantMonth.month, monthShortFmt, todayKey, anchorDateKey],
  );

  const { activeRows, inactiveRows, dayLoads, maxDayLoad, totalVisibleRuns } = React.useMemo(() => {
    const dayIndexByKey = new Map<string, number>();
    for (const d of trackDays) dayIndexByKey.set(d.dateKey, d.idx);

    const occsBySchedule = new Map<number, CalendarEventOccurrence[]>();
    for (const occ of occurrences) {
      if (!dayIndexByKey.has(occ.dateKey)) continue;
      const list = occsBySchedule.get(occ.scheduleId);
      if (list) list.push(occ);
      else occsBySchedule.set(occ.scheduleId, [occ]);
    }

    const loads = Array.from({ length: trackDays.length }, () => 0);
    const active: SwimlaneRowData[] = [];
    const inactive: SwimlaneRowData[] = [];
    let runs = 0;

    for (const schedule of schedules) {
      const built = buildRowSpans(
        schedule,
        occsBySchedule.get(schedule.id) ?? [],
        dayIndexByKey,
        trackDateKeys,
        visibleStartIdx,
        visibleEndIdx,
      );
      for (const idx of built.activeIndices) {
        loads[idx]++;
      }
      const row: SwimlaneRowData = {
        schedule,
        spans: built.spans,
        visibleDayCount: built.visibleDayCount,
        firstVisibleOccurrence: built.firstVisibleOccurrence,
      };
      if (built.visibleDayCount > 0) {
        active.push(row);
        runs += built.visibleDayCount;
      } else {
        inactive.push(row);
      }
    }

    const compareRows = (a: SwimlaneRowData, b: SwimlaneRowData) => {
      if (sortMode === "priority") {
        const rankDiff = (STATUS_SORT_RANK[a.schedule.status] ?? 9) - (STATUS_SORT_RANK[b.schedule.status] ?? 9);
        if (rankDiff !== 0) return rankDiff;
        const typeDiff = (a.schedule.schedule_type === "once" ? 0 : 1) - (b.schedule.schedule_type === "once" ? 0 : 1);
        if (typeDiff !== 0) return typeDiff;
      }
      const startDiff = scheduleStartMinutes(a.schedule) - scheduleStartMinutes(b.schedule);
      if (startDiff !== 0) return startDiff;
      const endDiff = scheduleEndMinutes(a.schedule) - scheduleEndMinutes(b.schedule);
      if (endDiff !== 0) return endDiff;
      if (sortMode === "time") {
        const rankDiff = (STATUS_SORT_RANK[a.schedule.status] ?? 9) - (STATUS_SORT_RANK[b.schedule.status] ?? 9);
        if (rankDiff !== 0) return rankDiff;
      }
      const nameDiff = a.schedule.name.localeCompare(b.schedule.name);
      if (nameDiff !== 0) return nameDiff;
      return a.schedule.id - b.schedule.id;
    };

    active.sort(compareRows);
    inactive.sort(compareRows);

    const visibleLoads = loads.slice(visibleStartIdx, visibleEndIdx);
    return {
      activeRows: active,
      inactiveRows: inactive,
      dayLoads: loads,
      maxDayLoad: Math.max(...visibleLoads, 1),
      totalVisibleRuns: runs,
    };
  }, [trackDays, trackDateKeys, occurrences, schedules, visibleStartIdx, visibleEndIdx, sortMode]);

  const todayIdx = trackDays.findIndex((d) => d.isToday);
  const trackWidthPct = (totalCols / Math.max(visibleCount, 1)) * 100;

  const headerTrackStyle = React.useMemo<React.CSSProperties>(
    () => ({
      width: `${trackWidthPct}%`,
      gridTemplateColumns: `repeat(${totalCols}, minmax(0, 1fr))`,
    }),
    [trackWidthPct, totalCols],
  );
  const gridTrackOuterStyle = React.useMemo<React.CSSProperties>(
    () => ({
      width: `${trackWidthPct}%`,
    }),
    [trackWidthPct],
  );
  const dayGridColsStyle = React.useMemo<React.CSSProperties>(
    () => ({
      gridTemplateColumns: `repeat(${totalCols}, minmax(0, 1fr))`,
    }),
    [totalCols],
  );

  const openScheduleDetail = (row: SwimlaneRowData) => {
    if (row.firstVisibleOccurrence) {
      onSelectOccurrence(row.firstVisibleOccurrence);
      return;
    }
    const fallbackDate =
      row.schedule.run_date && row.schedule.run_date.length > 0
        ? row.schedule.run_date
        : makeDateKey(dominantMonth.year, dominantMonth.month, 1);
    onSelectOccurrence({
      id: `${row.schedule.id}:${fallbackDate}:lane`,
      scheduleId: row.schedule.id,
      schedule: row.schedule,
      dateKey: fallbackDate,
      startMin: 0,
      endMin: 60,
      allDay: !row.schedule.end_time,
      displayTimeRange: formatScheduleWindow(row.schedule),
    });
  };

  const startPullDrag = (scheduleId: number, e: React.PointerEvent, source: "label" | "bar" | "card") => {
    if (e.button !== 0) return;
    e.stopPropagation();
    const wasExpanded = expandedCard?.scheduleId === scheduleId;
    let anchorLeft = expandedCard?.scheduleId === scheduleId ? expandedCard.anchorLeft : 8;
    let openAbove = expandedCard?.scheduleId === scheduleId ? expandedCard.openAbove : false;

    if (source !== "card") {
      const scrollEl = bodyScrollRef.current;
      const bodyRect = scrollEl?.getBoundingClientRect();
      const targetRect = (e.currentTarget as HTMLElement).getBoundingClientRect();
      const containerW = bodyRect?.width ?? EXPANDED_CARD_WIDTH + 16;
      if (source === "bar" && bodyRect) {
        const centerX = targetRect.left + targetRect.width / 2 - bodyRect.left;
        anchorLeft = Math.round(centerX - EXPANDED_CARD_WIDTH / 2);
      } else {
        anchorLeft = 8;
      }
      anchorLeft = Math.max(8, Math.min(anchorLeft, Math.max(8, containerW - EXPANDED_CARD_WIDTH - 8)));
      if (bodyRect) {
        const spaceBelow = bodyRect.bottom - targetRect.bottom;
        const spaceAbove = targetRect.top - bodyRect.top;
        openAbove = spaceBelow < 220 && spaceAbove >= 220;
      } else {
        openAbove = false;
      }
    }

    setPullDrag({
      scheduleId,
      originY: e.clientY,
      deltaY: 0,
      wasExpanded,
      anchorLeft,
      openAbove,
    });
  };

  const activeCard = React.useMemo(() => {
    const isPulling = Boolean(pullDrag);
    const targetId = pullDrag?.scheduleId ?? expandedCard?.scheduleId ?? null;
    if (targetId === null) return null;

    let previewHeight: number | null = null;
    if (pullDrag) {
      if (!pullDrag.wasExpanded) {
        if (pullDrag.deltaY < 14) return null;
        previewHeight = Math.max(56, Math.min(260, pullDrag.deltaY + 28));
      } else {
        const shrunk = 210 + pullDrag.deltaY;
        previewHeight = Math.max(48, Math.min(280, shrunk));
      }
    }

    const anchorLeft = pullDrag?.anchorLeft ?? expandedCard?.anchorLeft ?? 8;
    const openAbove = pullDrag?.openAbove ?? expandedCard?.openAbove ?? false;

    const activeIdx = activeRows.findIndex((r) => r.schedule.id === targetId);
    if (activeIdx >= 0) {
      return {
        row: activeRows[activeIdx],
        rowTopPx: activeIdx * LANE_ROW_HEIGHT,
        anchorLeft,
        openAbove,
        previewHeight,
        isPulling,
      };
    }
    if (showInactive) {
      const inactiveIdx = inactiveRows.findIndex((r) => r.schedule.id === targetId);
      if (inactiveIdx >= 0) {
        return {
          row: inactiveRows[inactiveIdx],
          rowTopPx: activeRows.length * LANE_ROW_HEIGHT + INACTIVE_HEADER_HEIGHT + inactiveIdx * LANE_ROW_HEIGHT,
          anchorLeft,
          openAbove,
          previewHeight,
          isPulling,
        };
      }
    }
    return null;
  }, [activeRows, inactiveRows, showInactive, expandedCard, pullDrag]);

  const renderLeftLabel = (row: SwimlaneRowData, muted = false) => {
    const { schedule } = row;
    const vis = LANE_STATUS_VISUAL[schedule.status] ?? LANE_STATUS_VISUAL.waiting;
    const isOnce = schedule.schedule_type === "once";
    const cadenceLabel = translate(cadenceKey(schedule));
    const windowText = formatScheduleWindow(schedule);
    const isExpanded = expandedCard?.scheduleId === schedule.id;

    return (
      <div
        key={schedule.id}
        className={cn(
          "group/lane relative h-[46px] border-border/50 border-b bg-background transition-colors",
          isExpanded && "bg-muted/35",
          muted && "opacity-55",
        )}
      >
        <button
          type="button"
          onClick={() => openScheduleDetail(row)}
          className="flex h-[46px] w-full items-center gap-2 px-3 pb-1 text-left transition-colors hover:bg-muted/30"
          title={`${schedule.name} · ${windowText}`}
        >
          <span className="relative flex size-2 shrink-0 items-center justify-center">
            {schedule.status === "running" && (
              <span className="absolute inline-flex size-2.5 animate-ping rounded-full bg-emerald-400 opacity-60" />
            )}
            <span className={cn("relative size-2 rounded-full", vis.dot)} />
          </span>

          <div className="min-w-0 flex-1">
            <div className="flex items-center justify-between gap-1.5">
              <span className="truncate font-medium text-xs leading-tight">{schedule.name}</span>
              {row.visibleDayCount > 0 && (
                <span className="shrink-0 font-mono text-[10px] text-muted-foreground tabular-nums">
                  {translate("schedule.month.runDays", { count: row.visibleDayCount })}
                </span>
              )}
            </div>
            <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-muted-foreground">
              <span
                className={cn(
                  "shrink-0 rounded px-1 py-0 font-medium text-[9px]",
                  isOnce
                    ? "bg-indigo-500/12 text-indigo-600 dark:bg-indigo-500/20 dark:text-indigo-300"
                    : "bg-muted text-muted-foreground",
                )}
              >
                {cadenceLabel}
              </span>
              <span className="truncate font-mono tabular-nums">{windowText}</span>
              {schedule.task_ids.length > 0 && (
                <span className="ml-auto shrink-0 font-mono text-[9px] tabular-nums opacity-75">
                  #{schedule.task_ids.length}
                </span>
              )}
            </div>
          </div>
        </button>

        {/* Pull-down handle matching Week/Day cards */}
        <button
          type="button"
          tabIndex={-1}
          data-no-calendar-swipe="true"
          data-month-expand-handle="true"
          aria-expanded={isExpanded}
          title={
            isExpanded ? translate("schedule.calendar.collapseDetails") : translate("schedule.calendar.expandDetails")
          }
          onPointerDown={(e) => startPullDrag(schedule.id, e, "label")}
          className={cn(
            "absolute inset-x-0 bottom-0 z-10 flex h-2.5 cursor-ns-resize items-center justify-center transition-opacity hover:bg-muted/40",
            isExpanded ? "opacity-90" : "opacity-30 group-hover/lane:opacity-100",
          )}
        >
          <span className="h-0.5 w-6 rounded-full bg-muted-foreground/60" />
        </button>
      </div>
    );
  };

  const renderTrackRow = (row: SwimlaneRowData, muted = false) => {
    const { schedule } = row;
    const vis = LANE_STATUS_VISUAL[schedule.status] ?? LANE_STATUS_VISUAL.waiting;
    const isOnce = schedule.schedule_type === "once";
    const windowText = formatScheduleWindow(schedule);
    const shortStart = schedule.start_time.slice(0, 5);
    const isExpanded = expandedCard?.scheduleId === schedule.id;

    return (
      <div
        key={schedule.id}
        className={cn(
          "group/row relative h-[46px] border-border/50 border-b transition-colors hover:bg-muted/15",
          isExpanded && "bg-muted/20",
          muted && "opacity-55",
        )}
      >
        <div className="relative h-full">
          <div className="grid h-full" style={dayGridColsStyle}>
            {trackDays.map((d) => (
              <button
                key={d.dateKey}
                type="button"
                aria-label={translate("schedule.month.createAtDay", { date: d.dateKey })}
                onClick={() => onCreateAtSlot(d.dateKey, 9 * 60, 10 * 60)}
                className={cn(
                  "group/cell relative border-border/25 border-r transition-colors last:border-r-0 hover:bg-accent/35",
                  d.isMonthStart && "border-l border-l-border/80",
                  d.isWeekend && "bg-muted/20",
                  d.isToday && "bg-blue-500/[0.045]",
                )}
              >
                <PlusIcon className="pointer-events-none absolute top-1/2 left-1/2 size-3 -translate-x-1/2 -translate-y-1/2 text-muted-foreground/40 opacity-0 transition-opacity group-hover/cell:opacity-100" />
              </button>
            ))}
          </div>

          {/* Continuous merged horizontal bars */}
          {row.spans.length > 0 && (
            <div className="pointer-events-none absolute inset-0 grid items-center py-2" style={dayGridColsStyle}>
              {row.spans.map((span) => {
                const anySelected = span.occurrences.some((o) => o.id === selectedOccurrenceId);
                const barLabel = span.spanDays >= 2 ? windowText : shortStart;

                return (
                  <div
                    key={span.key}
                    style={{ gridColumn: `${span.startIdx + 1} / span ${span.spanDays}` }}
                    className="pointer-events-auto flex h-full items-center px-[2px]"
                  >
                    <div
                      className={cn(
                        "group/bar relative flex h-6 w-full items-center overflow-hidden border transition-all",
                        span.continuesBeforeTrack ? "rounded-l-none border-l-dashed" : "rounded-l-[5px]",
                        span.continuesAfterTrack ? "rounded-r-none border-r-dashed" : "rounded-r-[5px]",
                        isOnce ? vis.barOnce : vis.bar,
                        anySelected && vis.barSelected,
                      )}
                    >
                      {/* Crisp left accent edge for recurring bars */}
                      {!isOnce && (
                        <span
                          aria-hidden="true"
                          className={cn("pointer-events-none absolute inset-y-0 left-0 w-[3px]", vis.accent)}
                        />
                      )}

                      {/* Per-day interactive slices inside the continuous bar */}
                      <div
                        className="grid h-full w-full divide-x divide-current/10"
                        style={{ gridTemplateColumns: `repeat(${span.spanDays}, minmax(0, 1fr))` }}
                      >
                        {span.occurrences.map((occ) => {
                          const dateLabel =
                            span.spanDays > 1 && isOnce ? `${span.startDateKey} → ${span.endDateKey}` : occ.dateKey;
                          const titleText = `${schedule.name}\n${dateLabel} · ${occ.displayTimeRange}${
                            span.overnight ? ` (${translate("schedule.month.overnight")})` : ""
                          }`;
                          return (
                            <button
                              key={occ.id}
                              type="button"
                              title={titleText}
                              onMouseEnter={() => setHoveredInfo({ schedule, occ, span })}
                              onMouseLeave={() => setHoveredInfo((cur) => (cur?.occ.id === occ.id ? null : cur))}
                              onClick={(e) => {
                                e.stopPropagation();
                                onSelectOccurrence(occ);
                              }}
                              className="h-full w-full cursor-pointer transition-colors hover:bg-current/10"
                            />
                          );
                        })}
                      </div>

                      {/* Centered readable time window label (no mystery dots) */}
                      <span
                        className={cn(
                          "pointer-events-none absolute inset-0 flex items-center justify-center truncate px-1.5 font-medium font-mono tracking-tight",
                          span.spanDays >= 2 ? "text-[10px]" : "text-[9px]",
                        )}
                      >
                        {barLabel}
                      </span>

                      {/* Subtle right edge indicator for overnight runs */}
                      {span.overnight && (
                        <span
                          aria-hidden="true"
                          className="pointer-events-none absolute inset-y-0 right-0 w-[3px] bg-current opacity-35"
                        />
                      )}

                      {/* Bottom pull-to-expand handle directly on bar (matching Week/Day event cards) */}
                      <button
                        type="button"
                        tabIndex={-1}
                        data-no-calendar-swipe="true"
                        data-month-expand-handle="true"
                        aria-expanded={isExpanded}
                        title={
                          isExpanded
                            ? translate("schedule.calendar.collapseDetails")
                            : translate("schedule.calendar.expandDetails")
                        }
                        onPointerDown={(e) => startPullDrag(schedule.id, e, "bar")}
                        className="absolute inset-x-0 bottom-0 z-10 flex h-2 cursor-ns-resize items-center justify-center opacity-0 transition-opacity group-hover/bar:opacity-100"
                      >
                        <span className="h-[2px] w-5 rounded-full bg-current opacity-55" />
                      </button>
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </div>
    );
  };

  return (
    <div
      key="month"
      ref={slide.containerRef}
      onPointerDown={slide.onPointerDown}
      onClickCapture={slide.onClickCapture}
      className="flex min-h-0 min-w-0 flex-1 touch-pan-y select-none flex-col overflow-hidden overscroll-x-contain bg-background"
    >
      {/* Sticky top header row: fixed left lane header + continuously sliding day header track */}
      <div
        className="grid shrink-0 border-b bg-background/95 backdrop-blur-xs"
        style={{ gridTemplateColumns: "236px minmax(0, 1fr)" }}
      >
        <div className="flex flex-col justify-between gap-1.5 border-r px-3 py-2">
          <div className="flex items-center justify-between gap-2" title={translate("schedule.month.laneHint")}>
            <span className="font-semibold text-xs">{translate("schedule.month.laneTitle")}</span>
            <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground tabular-nums">
              {activeRows.length}/{schedules.length}
            </span>
          </div>
          <fieldset
            aria-label={translate("schedule.month.sortLabel")}
            data-no-calendar-swipe="true"
            className="grid grid-cols-2 rounded-md border bg-muted/45 p-0.5 text-[10px]"
          >
            {(["time", "priority"] as const).map((mode) => {
              const active = sortMode === mode;
              return (
                <button
                  key={mode}
                  type="button"
                  aria-pressed={active}
                  onClick={() => changeSortMode(mode)}
                  className={cn(
                    "cursor-pointer truncate rounded-[4px] px-1.5 py-0.5 font-medium transition-colors",
                    active ? "bg-background text-foreground shadow-xs" : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {translate(mode === "time" ? "schedule.month.sortByTime" : "schedule.month.sortByPriority")}
                </button>
              );
            })}
          </fieldset>
        </div>

        <div ref={slide.viewportRef} className="min-w-0 overflow-hidden">
          <div ref={slide.headerTrackRef} className="grid will-change-transform" style={headerTrackStyle}>
            {trackDays.map((d) => {
              const load = dayLoads[d.idx] ?? 0;
              const loadRatio = load > 0 ? Math.max(0.2, load / maxDayLoad) : 0;
              let loadBarClass = "bg-blue-500/45";
              if (load >= 5) loadBarClass = "bg-amber-500/80";
              else if (load >= 3) loadBarClass = "bg-blue-500/75";

              return (
                <div
                  key={d.dateKey}
                  className={cn(
                    "flex flex-col items-center border-border/30 border-r pt-1.5 pb-1 last:border-r-0",
                    d.isMonthStart && "border-l border-l-border/80",
                    d.isWeekend && "bg-muted/25",
                    d.isToday && "bg-blue-500/[0.06]",
                    !d.inDominantMonth && "opacity-65",
                  )}
                >
                  <span
                    className={cn(
                      "text-[10px] text-muted-foreground leading-none",
                      d.isWeekend && "text-muted-foreground/70",
                      d.isMonthStart && "font-semibold text-foreground/80",
                      d.isToday && "font-semibold text-blue-600 dark:text-blue-400",
                    )}
                  >
                    {d.isMonthStart ? d.shortMonth : translate(`schedule.calendar.weekdayShort.${d.weekday}`)}
                  </span>
                  <button
                    type="button"
                    data-calendar-event="true"
                    onClick={() => onSelectDay(d.dateKey)}
                    className={cn(
                      "mt-1 flex size-6 items-center justify-center rounded-full font-medium text-xs tabular-nums transition-colors hover:bg-accent",
                      d.isAnchor && !d.isToday && "ring-1 ring-blue-500/50",
                      d.isToday && "bg-blue-600 text-white hover:bg-blue-700",
                    )}
                  >
                    {d.day}
                  </button>

                  {/* Daily load density micro-indicator */}
                  <div
                    className="mt-1 flex h-3.5 w-full flex-col items-center justify-end px-1"
                    title={load > 0 ? translate("schedule.calendar.dayEventCount", { count: load }) : undefined}
                  >
                    {load > 0 && (
                      <>
                        <span className="font-mono text-[8px] text-muted-foreground tabular-nums leading-none">
                          {load}
                        </span>
                        <div className="mt-0.5 h-1 w-full overflow-hidden rounded-full bg-muted/80">
                          <div
                            className={cn("h-full rounded-full", loadBarClass)}
                            style={{ width: `${Math.round(loadRatio * 100)}%` }}
                          />
                        </div>
                      </>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>
      </div>

      {/* Vertically scrollable swimlane body: fixed left labels + synchronized horizontal sliding track */}
      {schedules.length === 0 ? (
        <div className="flex flex-1 items-center justify-center p-10 text-muted-foreground text-sm">
          {translate("schedule.month.empty")}
        </div>
      ) : (
        <div ref={bodyScrollRef} className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden">
          <div className="relative grid min-h-full" style={{ gridTemplateColumns: "236px minmax(0, 1fr)" }}>
            {/* Left column: pinned schedule labels */}
            <div className="flex flex-col border-r bg-background">
              {activeRows.map((row) => renderLeftLabel(row, false))}
              {inactiveRows.length > 0 && (
                <>
                  <button
                    type="button"
                    onClick={() => setShowInactive((v) => !v)}
                    className="flex h-[30px] w-full items-center gap-1.5 border-b bg-muted/25 px-3 text-left font-medium text-[11px] text-muted-foreground transition-colors hover:bg-muted/40 hover:text-foreground"
                  >
                    {showInactive ? (
                      <ChevronDownIcon className="size-3.5 shrink-0" />
                    ) : (
                      <ChevronRightIcon className="size-3.5 shrink-0" />
                    )}
                    <span className="truncate">
                      {translate("schedule.month.inactiveGroup", { count: inactiveRows.length })}
                    </span>
                  </button>
                  {showInactive && inactiveRows.map((row) => renderLeftLabel(row, true))}
                </>
              )}
              <div className="flex-1" />
            </div>

            {/* Right column: clipped viewport + single GPU sliding track */}
            <div className="relative min-w-0 overflow-hidden">
              <div
                ref={slide.gridTrackRef}
                className="relative flex min-h-full flex-col will-change-transform"
                style={gridTrackOuterStyle}
              >
                {activeRows.map((row) => renderTrackRow(row, false))}

                {inactiveRows.length > 0 && (
                  <>
                    <div className="h-[30px] border-b bg-muted/20" />
                    {showInactive && inactiveRows.map((row) => renderTrackRow(row, true))}
                  </>
                )}

                {/* Remaining vertical background columns */}
                <div className="grid flex-1" style={dayGridColsStyle}>
                  {trackDays.map((d) => (
                    <div
                      key={d.dateKey}
                      className={cn(
                        "border-border/20 border-r last:border-r-0",
                        d.isMonthStart && "border-l border-l-border/70",
                        d.isWeekend && "bg-muted/15",
                        d.isToday && "bg-blue-500/[0.03]",
                      )}
                    />
                  ))}
                </div>

                {/* Full-height today vertical guide line */}
                {todayIdx >= 0 && (
                  <div
                    aria-hidden="true"
                    className="pointer-events-none absolute inset-y-0 z-10 w-[1.5px] bg-blue-500/55"
                    style={{ left: `${((todayIdx + 0.5) / totalCols) * 100}%` }}
                  />
                )}
              </div>
            </div>

            {/* Compact floating detail card anchored to the pulled lane/bar (matching Week/Day pull-down) */}
            {activeCard &&
              (() => {
                const { row, rowTopPx, anchorLeft, openAbove, previewHeight, isPulling } = activeCard;
                const { schedule } = row;
                const vis = LANE_STATUS_VISUAL[schedule.status] ?? LANE_STATUS_VISUAL.waiting;
                const windowText = formatScheduleWindow(schedule);
                const linkedTasks = schedule.task_ids.map((id) => ({ id, task: taskById.get(id) }));
                const posStyle: React.CSSProperties = {
                  left: `${anchorLeft}px`,
                  ...(openAbove && !isPulling
                    ? { bottom: `calc(100% - ${rowTopPx + 2}px)` }
                    : { top: `${rowTopPx + LANE_ROW_HEIGHT - 2}px` }),
                  ...(previewHeight !== null ? { height: `${previewHeight}px` } : {}),
                };
                return (
                  <div
                    data-month-expand-card="true"
                    data-no-calendar-swipe="true"
                    style={posStyle}
                    className={cn(
                      "absolute z-30 flex max-h-[300px] w-[320px] max-w-[calc(100%-16px)] flex-col overflow-hidden rounded-lg border bg-popover/98 text-popover-foreground shadow-lg ring-1 ring-border/75 backdrop-blur-xs",
                      !isPulling && "transition-[height] duration-150 ease-out",
                    )}
                  >
                    <div className="flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto px-3 pt-2.5 pb-2 text-[11px]">
                      {/* Header: status dot + title + status badge */}
                      <div className="flex items-start justify-between gap-2">
                        <div className="flex min-w-0 items-center gap-1.5">
                          <span className={cn("size-2 shrink-0 rounded-full", vis.dot)} />
                          <span className="break-words font-semibold text-xs leading-snug">{schedule.name}</span>
                        </div>
                        <Badge variant="outline" className={cn("h-4 shrink-0 px-1.5 text-[10px]", vis.pill)}>
                          {statusText(schedule)}
                        </Badge>
                      </div>

                      {/* Time window, rule & timezone */}
                      <div className="flex flex-wrap items-center gap-1 font-mono text-[10px] text-muted-foreground">
                        <span>{windowText}</span>
                        <span>·</span>
                        <span>{windowLabel(schedule)}</span>
                      </div>
                      <div className="text-[10px] text-muted-foreground">{timezoneLabel(schedule)}</div>

                      {/* Proxy route if configured */}
                      {schedule.proxy_mode && schedule.proxy_mode !== "inherit" ? (
                        <div className="flex items-center gap-1 text-[10px] text-muted-foreground">
                          <RouteIcon className="size-3 shrink-0" />
                          <span className="truncate font-mono">
                            {formatProxyRouteSummary(
                              {
                                mode: schedule.proxy_mode,
                                proxy_pool_id: schedule.proxy_pool_id,
                                proxy_url: schedule.proxy_url,
                                effective_proxy: schedule.effective_proxy,
                              },
                              isEn,
                              proxyPool,
                            )}
                          </span>
                        </div>
                      ) : null}

                      {/* Remark */}
                      {schedule.remark ? (
                        <p className="rounded bg-muted/45 px-2 py-1 text-[10px] text-muted-foreground leading-relaxed">
                          {schedule.remark}
                        </p>
                      ) : null}

                      {/* Linked tasks */}
                      <div className="space-y-0.5 border-t pt-1.5">
                        <div className="flex items-center gap-1 font-medium text-[10px] text-muted-foreground">
                          <ListChecksIcon className="size-3 shrink-0" />
                          <span>
                            {linkedTasks.length > 0
                              ? translate("schedule.calendar.boundTasksCount", { count: linkedTasks.length })
                              : translate("schedule.calendar.noBoundTasks")}
                          </span>
                        </div>
                        {linkedTasks.length > 0 ? (
                          <div className="space-y-0.5">
                            {linkedTasks.slice(0, 4).map(({ id, task }) => (
                              <Link
                                key={id}
                                href={`/function/tasks/detail?id=${encodeURIComponent(String(id))}`}
                                className="flex items-center justify-between gap-2 rounded px-1.5 py-0.5 text-[10px] hover:bg-muted"
                              >
                                <span className="truncate font-medium">
                                  #{id} {task?.name?.trim() || task?.description || ""}
                                </span>
                                {task?.status ? (
                                  <span className="shrink-0 text-[9px] text-muted-foreground">{task.status}</span>
                                ) : null}
                              </Link>
                            ))}
                          </div>
                        ) : null}
                      </div>
                    </div>

                    {/* Compact inline action bar */}
                    <div className="flex flex-wrap items-center gap-1 border-t bg-muted/20 px-2.5 py-1.5">
                      <Button
                        type="button"
                        size="xs"
                        className="h-6 rounded-full bg-blue-600 px-2 text-[10px] text-white hover:bg-blue-700"
                        onClick={() => void onAction(schedule.id, "run")}
                      >
                        <ZapIcon className="mr-0.5 size-3" />
                        {translate("schedule.runNow")}
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        className="h-6 rounded-full px-2 text-[10px]"
                        onClick={() => void onAction(schedule.id, schedule.enabled ? "pause" : "resume")}
                      >
                        {schedule.enabled ? (
                          <PauseIcon className="mr-0.5 size-3" />
                        ) : (
                          <PlayIcon className="mr-0.5 size-3" />
                        )}
                        {schedule.enabled ? translate("schedule.pause") : translate("schedule.enable")}
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        className="h-6 px-1.5 text-[10px]"
                        onClick={() => {
                          setExpandedCard(null);
                          onEdit(schedule);
                        }}
                      >
                        <PencilIcon className="mr-0.5 size-3" />
                        {translate("schedule.edit")}
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant="ghost"
                        className="ml-auto h-6 px-1.5 text-[10px] text-muted-foreground"
                        onClick={() => {
                          setExpandedCard(null);
                          openScheduleDetail(row);
                        }}
                      >
                        <HistoryIcon className="mr-0.5 size-3" />
                        {translate("schedule.calendar.fullDetails")}
                      </Button>
                    </div>

                    {/* Bottom pull-up / click-to-collapse handle */}
                    <button
                      type="button"
                      tabIndex={-1}
                      data-no-calendar-swipe="true"
                      data-month-expand-handle="true"
                      aria-expanded={true}
                      title={translate("schedule.calendar.collapseDetails")}
                      onPointerDown={(e) => startPullDrag(schedule.id, e, "card")}
                      className="flex h-3.5 shrink-0 cursor-ns-resize items-center justify-center border-t bg-muted/35 transition-colors hover:bg-muted/65"
                    >
                      <span className="h-0.5 w-7 rounded-full bg-muted-foreground/55" />
                    </button>
                  </div>
                );
              })()}
          </div>
        </div>
      )}

      {/* Bottom status / hover preview bar */}
      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t bg-muted/15 px-3 py-1.5 text-[11px] text-muted-foreground">
        {hoveredInfo ? (
          <div className="flex min-w-0 items-center gap-2 text-foreground">
            <span
              className={cn(
                "size-2 shrink-0 rounded-full",
                (LANE_STATUS_VISUAL[hoveredInfo.schedule.status] ?? LANE_STATUS_VISUAL.waiting).dot,
              )}
            />
            <span className="truncate font-medium">{hoveredInfo.schedule.name}</span>
            <span className="shrink-0 font-mono text-muted-foreground tabular-nums">
              {hoveredInfo.span.spanDays > 1 && hoveredInfo.schedule.schedule_type === "once"
                ? `${hoveredInfo.span.startDateKey} → ${hoveredInfo.span.endDateKey}`
                : hoveredInfo.occ.dateKey}
            </span>
            <span className="shrink-0 font-mono tabular-nums">{hoveredInfo.occ.displayTimeRange}</span>
            {hoveredInfo.span.overnight && (
              <span className="rounded bg-muted px-1 py-0 text-[10px] text-muted-foreground">
                {translate("schedule.month.overnight")}
              </span>
            )}
          </div>
        ) : (
          <div className="flex flex-wrap items-center gap-3">
            {(["running", "waiting", "outside", "completed", "paused", "error"] as const).map((st) => (
              <span key={st} className="inline-flex items-center gap-1">
                <span className={cn("size-1.5 rounded-full", LANE_STATUS_VISUAL[st].dot)} />
                <span>{translate(`schedule.status.${st}`)}</span>
              </span>
            ))}
            <span className="hidden text-muted-foreground/70 md:inline">
              · {translate("schedule.calendar.swipeHint")}
            </span>
          </div>
        )}
        <span className="shrink-0 font-mono text-[10px] tabular-nums">
          {translate("schedule.month.footerSummary", { active: activeRows.length, runs: totalVisibleRuns })}
        </span>
      </div>
    </div>
  );
}
