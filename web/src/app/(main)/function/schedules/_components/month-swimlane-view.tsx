"use client";

import * as React from "react";

import { ChevronDownIcon, ChevronRightIcon, PlusIcon } from "lucide-react";

import { useLiveTranslation } from "@/i18n/use-live-translation";
import { type CalendarEventOccurrence, makeDateKey, parseDateKey, weekdayOfDateKey } from "@/lib/schedule-calendar";
import type { TaskSchedule } from "@/lib/types";
import { cn } from "@/lib/utils";

interface StatusVisual {
  dot: string;
  accent: string;
  bar: string;
  barOnce: string;
  barSelected: string;
}

const LANE_STATUS_VISUAL: Record<TaskSchedule["status"], StatusVisual> = {
  running: {
    dot: "bg-emerald-500",
    accent: "bg-emerald-500",
    bar: "bg-emerald-500/16 border-emerald-500/35 text-emerald-950 dark:bg-emerald-500/22 dark:border-emerald-400/40 dark:text-emerald-100",
    barOnce: "bg-emerald-500/90 border-emerald-600 text-white dark:bg-emerald-600 dark:border-emerald-400",
    barSelected: "ring-2 ring-emerald-500 ring-offset-1 ring-offset-background",
  },
  waiting: {
    dot: "bg-blue-500",
    accent: "bg-blue-500",
    bar: "bg-blue-500/12 border-blue-500/30 text-blue-950 dark:bg-blue-500/20 dark:border-blue-400/35 dark:text-blue-100",
    barOnce: "bg-indigo-500/90 border-indigo-600 text-white dark:bg-indigo-600 dark:border-indigo-400",
    barSelected: "ring-2 ring-blue-500 ring-offset-1 ring-offset-background",
  },
  outside: {
    dot: "bg-orange-500",
    accent: "bg-orange-500",
    bar: "bg-orange-500/14 border-orange-500/35 text-orange-950 dark:bg-orange-500/20 dark:border-orange-400/40 dark:text-orange-100",
    barOnce: "bg-orange-500/90 border-orange-600 text-white dark:bg-orange-600 dark:border-orange-400",
    barSelected: "ring-2 ring-orange-500 ring-offset-1 ring-offset-background",
  },
  completed: {
    dot: "bg-sky-500",
    accent: "bg-sky-500",
    bar: "bg-sky-500/14 border-sky-500/30 text-sky-950 dark:bg-sky-500/20 dark:border-sky-400/35 dark:text-sky-100",
    barOnce: "bg-sky-600/90 border-sky-700 text-white dark:bg-sky-600 dark:border-sky-400",
    barSelected: "ring-2 ring-sky-500 ring-offset-1 ring-offset-background",
  },
  paused: {
    dot: "bg-slate-400",
    accent: "bg-slate-400",
    bar: "bg-slate-400/15 border-slate-400/35 text-slate-700 dark:bg-slate-500/20 dark:border-slate-500/40 dark:text-slate-300",
    barOnce: "bg-slate-500/80 border-slate-600 text-white",
    barSelected: "ring-2 ring-slate-400 ring-offset-1 ring-offset-background",
  },
  error: {
    dot: "bg-rose-500",
    accent: "bg-rose-500",
    bar: "bg-rose-500/16 border-rose-500/40 text-rose-950 dark:bg-rose-500/24 dark:border-rose-400/45 dark:text-rose-100",
    barOnce: "bg-rose-600/90 border-rose-700 text-white dark:bg-rose-600 dark:border-rose-400",
    barSelected: "ring-2 ring-rose-500 ring-offset-1 ring-offset-background",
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
  selectedOccurrenceId,
  onSelectOccurrence,
  onSelectDay,
  onCreateAtSlot,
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
  selectedOccurrenceId: string | null;
  onSelectOccurrence: (occ: CalendarEventOccurrence) => void;
  onSelectDay: (dateKey: string) => void;
  onCreateAtSlot: (dateKey: string, startMin: number, endMin: number) => void;
}) {
  const { t: translate } = useLiveTranslation();
  const [showInactive, setShowInactive] = React.useState(false);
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
      const rankDiff = (STATUS_SORT_RANK[a.schedule.status] ?? 9) - (STATUS_SORT_RANK[b.schedule.status] ?? 9);
      if (rankDiff !== 0) return rankDiff;
      const typeDiff = (a.schedule.schedule_type === "once" ? 0 : 1) - (b.schedule.schedule_type === "once" ? 0 : 1);
      if (typeDiff !== 0) return typeDiff;
      const timeDiff = a.schedule.start_time.localeCompare(b.schedule.start_time);
      if (timeDiff !== 0) return timeDiff;
      return a.schedule.name.localeCompare(b.schedule.name);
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
  }, [trackDays, trackDateKeys, occurrences, schedules, visibleStartIdx, visibleEndIdx]);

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

  const renderLeftLabel = (row: SwimlaneRowData, muted = false) => {
    const { schedule } = row;
    const vis = LANE_STATUS_VISUAL[schedule.status] ?? LANE_STATUS_VISUAL.waiting;
    const isOnce = schedule.schedule_type === "once";
    const cadenceLabel = translate(cadenceKey(schedule));
    const windowText = formatScheduleWindow(schedule);

    return (
      <button
        key={schedule.id}
        type="button"
        onClick={() => openScheduleDetail(row)}
        className={cn(
          "flex h-[46px] w-full items-center gap-2 border-border/50 border-b bg-background px-3 text-left transition-colors hover:bg-muted/30",
          muted && "opacity-55",
        )}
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
    );
  };

  const renderTrackRow = (row: SwimlaneRowData, muted = false) => {
    const { schedule } = row;
    const vis = LANE_STATUS_VISUAL[schedule.status] ?? LANE_STATUS_VISUAL.waiting;
    const isOnce = schedule.schedule_type === "once";
    const windowText = formatScheduleWindow(schedule);
    const shortStart = schedule.start_time.slice(0, 5);

    return (
      <div
        key={schedule.id}
        className={cn(
          "relative h-[46px] border-border/50 border-b transition-colors hover:bg-muted/15",
          muted && "opacity-55",
        )}
      >
        {/* Background clickable day cells */}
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
                      "relative flex h-6 w-full items-center overflow-hidden border transition-all",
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
                  </div>
                </div>
              );
            })}
          </div>
        )}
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
        <div className="flex flex-col justify-center border-r px-3 py-2">
          <div className="flex items-center justify-between gap-2">
            <span className="font-semibold text-xs">{translate("schedule.month.laneTitle")}</span>
            <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground tabular-nums">
              {activeRows.length}/{schedules.length}
            </span>
          </div>
          <span className="mt-0.5 truncate text-[10px] text-muted-foreground">
            {translate("schedule.month.laneHint")}
          </span>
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
        <div className="min-h-0 flex-1 overflow-y-auto overflow-x-hidden">
          <div className="grid min-h-full" style={{ gridTemplateColumns: "236px minmax(0, 1fr)" }}>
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
