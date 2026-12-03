"use client";

import * as React from "react";

import Link from "next/link";

import type { TFunction } from "i18next";
import {
  CalendarIcon,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  ClockIcon,
  CopyIcon,
  HistoryIcon,
  ListChecksIcon,
  PanelLeftClose,
  PanelLeftOpen,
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
  buildRollingDateKeys,
  buildScheduleInputFromDrag,
  type CalendarClockMode,
  type CalendarEventOccurrence,
  type CalendarViewMode,
  expandSchedulesForDateKeys,
  formatGMTOffset,
  formatMinutesAsClock,
  layoutDayTimedEvents,
  makeDateKey,
  parseClockMinutes,
  parseDateKey,
  resolveDisplayOffsetMinutes,
  startOfWeekDateKey,
  toZonedParts,
} from "@/lib/schedule-calendar";
import { scheduleDisplay } from "@/lib/schedule-display";
import type { ProxyPoolEntry, Task, TaskSchedule } from "@/lib/types";
import { cn } from "@/lib/utils";
import { MonthSwimlaneView } from "./month-swimlane-view";

const EXPANDED_HOUR_HEIGHT = 52; // px per hour in expanded mode
const MIN_FIT_HOUR_HEIGHT = 22; // minimum px per hour in auto-fit mode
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
  originClientX: number;
  originClientY: number;
  originDayIndex: number;
  previewDateKey: string;
  previewStartMin: number;
  previewEndMin: number;
  moved: boolean;
};

type ExpandDragState = {
  occId: string;
  originY: number;
  deltaY: number;
  wasExpanded: boolean;
};

const useIsomorphicLayoutEffect = typeof window !== "undefined" ? React.useLayoutEffect : React.useEffect;


function addYearMonth(year: number, month: number, deltaMonths: number): { year: number; month: number } {
  const d = new Date(Date.UTC(year, month - 1 + deltaMonths, 1));
  return { year: d.getUTCFullYear(), month: d.getUTCMonth() + 1 };
}

// Unified continuous track slider (horizontal or vertical) for Day, Week, Month, Year, and Mini Calendar:
// keeps fixed chrome (time axis / weekday headers / sidebar) pinned while individual day columns,
// week rows, or quarter columns glide smoothly 1:1 into view and snap onto exact unit boundaries.
function useContinuousTrackSlider({
  enabled,
  axis = "x",
  crossAxisWheel = false,
  attachKey,
  visibleUnits,
  bufferUnits,
  trackKey,
  onShiftUnits,
  shouldIgnorePointerDown,
  shouldIgnoreWheel,
}: {
  enabled: boolean;
  axis?: "x" | "y";
  crossAxisWheel?: boolean;
  attachKey: string;
  visibleUnits: number;
  bufferUnits: number;
  trackKey: string;
  onShiftUnits: (deltaUnits: number) => void;
  shouldIgnorePointerDown?: (target: HTMLElement | null) => boolean;
  shouldIgnoreWheel?: (target: HTMLElement | null) => boolean;
}) {
  const containerRef = React.useRef<HTMLDivElement>(null);
  const viewportRef = React.useRef<HTMLDivElement | null>(null);
  const headerTrackRef = React.useRef<HTMLDivElement>(null);
  const allDayTrackRef = React.useRef<HTMLDivElement>(null);
  const gridTrackRef = React.useRef<HTMLDivElement>(null);

  const totalUnits = visibleUnits + bufferUnits * 2;
  const basePct = (bufferUnits / totalUnits) * 100;

  const enabledRef = React.useRef(enabled);
  enabledRef.current = enabled;
  const axisRef = React.useRef(axis);
  axisRef.current = axis;
  const crossAxisRef = React.useRef(crossAxisWheel);
  crossAxisRef.current = crossAxisWheel;
  const visibleUnitsRef = React.useRef(visibleUnits);
  visibleUnitsRef.current = visibleUnits;
  const bufferUnitsRef = React.useRef(bufferUnits);
  bufferUnitsRef.current = bufferUnits;
  const basePctRef = React.useRef(basePct);
  basePctRef.current = basePct;
  const onShiftUnitsRef = React.useRef(onShiftUnits);
  onShiftUnitsRef.current = onShiftUnits;
  const ignorePointerRef = React.useRef(shouldIgnorePointerDown);
  ignorePointerRef.current = shouldIgnorePointerDown;
  const ignoreWheelRef = React.useRef(shouldIgnoreWheel);
  ignoreWheelRef.current = shouldIgnoreWheel;

  const offsetPxRef = React.useRef(0);
  const pendingWrapPxRef = React.useRef(0);
  const drawRafRef = React.useRef<number | null>(null);
  const snapRafRef = React.useRef<number | null>(null);
  const snapPendingCommitRef = React.useRef<(() => void) | null>(null);
  const suppressClickUntilRef = React.useRef(0);

  const getUnitSize = React.useCallback(() => {
    if (axisRef.current === "y") {
      const h = viewportRef.current?.clientHeight || containerRef.current?.clientHeight || 0;
      if (h > 0) return h / visibleUnitsRef.current;
      return 100;
    }
    const w = viewportRef.current?.clientWidth || containerRef.current?.clientWidth || 0;
    if (w > 0) return w / visibleUnitsRef.current;
    return visibleUnitsRef.current === 1 ? 420 : 140;
  }, []);

  const getSnapThreshold = React.useCallback(
    (unitSize: number, wrappedInGesture: boolean) => {
      if (visibleUnitsRef.current === 1) {
        return wrappedInGesture ? Math.min(unitSize * 0.35, 160) : Math.min(unitSize * 0.18, 120);
      }
      return wrappedInGesture ? Math.min(unitSize * 0.38, 140) : Math.min(unitSize * 0.22, 88);
    },
    [],
  );

  const applyOffsetNow = React.useCallback((px: number) => {
    offsetPxRef.current = px;
    const unitSize = getUnitSize();
    const maxDomPx = Math.max(unitSize * 0.5, (bufferUnitsRef.current - 0.05) * unitSize);
    const visualPx = Math.max(-maxDomPx, Math.min(maxDomPx, px));
    const pct = basePctRef.current;
    const transform =
      axisRef.current === "y"
        ? Math.abs(visualPx) < 0.05
          ? `translate3d(0, -${pct}%, 0)`
          : `translate3d(0, calc(-${pct}% + ${visualPx.toFixed(2)}px), 0)`
        : Math.abs(visualPx) < 0.05
          ? `translate3d(-${pct}%, 0, 0)`
          : `translate3d(calc(-${pct}% + ${visualPx.toFixed(2)}px), 0, 0)`;
    if (headerTrackRef.current) headerTrackRef.current.style.transform = transform;
    if (allDayTrackRef.current) allDayTrackRef.current.style.transform = transform;
    if (gridTrackRef.current) gridTrackRef.current.style.transform = transform;
  }, [getUnitSize]);

  const scheduleDraw = React.useCallback(() => {
    if (drawRafRef.current !== null) return;
    drawRafRef.current = window.requestAnimationFrame(() => {
      drawRafRef.current = null;
      applyOffsetNow(offsetPxRef.current);
    });
  }, [applyOffsetNow]);

  const cancelAnimations = React.useCallback((commitInFlight = false) => {
    if (drawRafRef.current !== null) {
      window.cancelAnimationFrame(drawRafRef.current);
      drawRafRef.current = null;
    }
    if (snapRafRef.current !== null) {
      window.cancelAnimationFrame(snapRafRef.current);
      snapRafRef.current = null;
    }
    const pendingCommit = snapPendingCommitRef.current;
    snapPendingCommitRef.current = null;
    if (commitInFlight && pendingCommit) {
      pendingCommit();
    }
  }, []);

  const clampStepOffset = React.useCallback((rawLogical: number, unitSize: number) => {
    const maxTravel = Math.max(unitSize, (bufferUnitsRef.current - 0.5) * unitSize);
    const maxDomPx = Math.max(unitSize * 0.5, (bufferUnitsRef.current - 0.08) * unitSize);
    const clampedLogical = Math.max(-maxTravel, Math.min(maxTravel, rawLogical));
    const rawDom = clampedLogical - pendingWrapPxRef.current;
    return Math.max(-maxDomPx, Math.min(maxDomPx, rawDom));
  }, []);

  const maybeWrapLive = React.useCallback((): number => {
    const unitSize = getUnitSize();
    const logical = offsetPxRef.current + pendingWrapPxRef.current;
    if (Math.abs(logical) < unitSize) return 0;
    const maxBuf = Math.max(1, bufferUnitsRef.current - 1);
    const rawSteps = logical > 0 ? -Math.floor(logical / unitSize) : Math.floor(-logical / unitSize);
    const steps = Math.max(-maxBuf, Math.min(maxBuf, rawSteps));
    if (steps === 0) return 0;
    pendingWrapPxRef.current += steps * unitSize;
    onShiftUnitsRef.current(steps);
    return steps;
  }, [getUnitSize]);

  const animateToDomOffset = React.useCallback(
    (targetDomPx: number, durationMs: number, onDone?: () => void) => {
      cancelAnimations(false);
      const startPx = offsetPxRef.current;
      const delta = targetDomPx - startPx;
      if (Math.abs(delta) < 0.5 || durationMs <= 0) {
        applyOffsetNow(targetDomPx);
        onDone?.();
        return;
      }
      const startTime = performance.now();
      const finish = () => {
        snapRafRef.current = null;
        snapPendingCommitRef.current = null;
        applyOffsetNow(targetDomPx);
        onDone?.();
      };
      snapPendingCommitRef.current = () => {
        applyOffsetNow(targetDomPx);
        onDone?.();
      };
      const tick = (now: number) => {
        const t = Math.min(1, (now - startTime) / durationMs);
        const eased = 1 - (1 - t) * (1 - t) * (1 - t);
        applyOffsetNow(startPx + delta * eased);
        if (t < 1) {
          snapRafRef.current = window.requestAnimationFrame(tick);
        } else {
          finish();
        }
      };
      snapRafRef.current = window.requestAnimationFrame(tick);
    },
    [applyOffsetNow, cancelAnimations],
  );

  const snapToNearestUnit = React.useCallback(
    (wrappedInGesture: boolean, quickFlickDir: -1 | 0 | 1 = 0) => {
      const unitSize = getUnitSize();
      const logical = offsetPxRef.current + pendingWrapPxRef.current;
      const threshold = getSnapThreshold(unitSize, wrappedInGesture);

      let stepUnits = 0;
      if (quickFlickDir !== 0 && !wrappedInGesture) {
        stepUnits = quickFlickDir;
      } else if (Math.abs(logical) >= threshold) {
        stepUnits =
          logical > 0
            ? -Math.max(1, Math.round(logical / unitSize))
            : Math.max(1, Math.round(-logical / unitSize));
      }
      const maxStep = Math.max(1, bufferUnitsRef.current);
      stepUnits = Math.max(-maxStep, Math.min(maxStep, stepUnits));

      const targetLogical = -stepUnits * unitSize;
      const targetDom = targetLogical - pendingWrapPxRef.current;
      const distRatio = Math.min(1, Math.abs(targetDom - offsetPxRef.current) / Math.max(1, unitSize));
      const duration = stepUnits === 0 ? 150 : Math.round(170 + distRatio * 70);

      animateToDomOffset(targetDom, duration, () => {
        if (stepUnits !== 0) {
          pendingWrapPxRef.current += stepUnits * unitSize;
          onShiftUnitsRef.current(stepUnits);
        } else if (pendingWrapPxRef.current === 0) {
          applyOffsetNow(0);
        }
      });
    },
    [animateToDomOffset, applyOffsetNow, getUnitSize, getSnapThreshold],
  );

  const slideByUnits = React.useCallback(
    (deltaUnits: number) => {
      if (deltaUnits === 0) return;
      cancelAnimations(true);
      const unitSize = getUnitSize();
      const maxBuf = bufferUnitsRef.current;
      if (Math.abs(deltaUnits) > maxBuf) {
        pendingWrapPxRef.current = 0;
        applyOffsetNow(0);
        onShiftUnitsRef.current(deltaUnits);
        return;
      }
      const targetDom = -deltaUnits * unitSize - pendingWrapPxRef.current;
      const duration = Math.abs(deltaUnits) > 1 ? 250 : 200;
      animateToDomOffset(targetDom, duration, () => {
        pendingWrapPxRef.current += deltaUnits * unitSize;
        onShiftUnitsRef.current(deltaUnits);
      });
    },
    [animateToDomOffset, applyOffsetNow, cancelAnimations, getUnitSize],
  );

  // Synchronously reconcile pixel offset when React commits shifted units (zero visual jump).
  useIsomorphicLayoutEffect(() => {
    if (!attachKey) return;
    if (pendingWrapPxRef.current !== 0) {
      const nextPx = offsetPxRef.current + pendingWrapPxRef.current;
      pendingWrapPxRef.current = 0;
      applyOffsetNow(nextPx);
    } else {
      applyOffsetNow(offsetPxRef.current);
    }
  }, [attachKey, trackKey, applyOffsetNow]);

  // Reset offset cleanly when switching layouts or mounting, and clear inline transforms on cleanup.
  useIsomorphicLayoutEffect(() => {
    if (!attachKey) return;
    const h = headerTrackRef.current;
    const a = allDayTrackRef.current;
    const g = gridTrackRef.current;
    cancelAnimations(false);
    pendingWrapPxRef.current = 0;
    applyOffsetNow(0);
    return () => {
      if (h) h.style.transform = "";
      if (a) a.style.transform = "";
      if (g) g.style.transform = "";
    };
  }, [attachKey, axis, visibleUnits, bufferUnits, applyOffsetNow, cancelAnimations]);

  React.useEffect(() => () => cancelAnimations(false), [cancelAnimations]);

  // Non-passive wheel listener: 1:1 continuous unit gliding on trackpad / wheel.
  React.useEffect(() => {
    if (!attachKey) return;
    const el = containerRef.current;
    if (!el) return;

    let wrappedInGesture = false;
    let idleTimer: number | null = null;

    const onWheel = (e: WheelEvent) => {
      if (!enabledRef.current) return;
      if (ignoreWheelRef.current?.(e.target as HTMLElement | null)) return;
      const absX = Math.abs(e.deltaX);
      const absY = Math.abs(e.deltaY);
      let delta = 0;
      if (axisRef.current === "y") {
        if (absY >= absX && absY > 0.5) {
          delta = e.deltaY;
        } else if (crossAxisRef.current && absX > absY * 1.15 && absX > 0.5) {
          delta = e.deltaX;
        } else {
          return;
        }
      } else {
        if (absX > absY * 1.15 && absX > 0.5) {
          delta = e.deltaX;
        } else if (e.shiftKey && absY > 0.5) {
          delta = e.deltaY;
        } else {
          return;
        }
      }

      if (e.deltaMode === 1) delta *= 24;
      else if (e.deltaMode === 2) delta *= 120;

      e.preventDefault();
      cancelAnimations(false);

      const unitSize = getUnitSize();
      const rawLogical = offsetPxRef.current + pendingWrapPxRef.current - delta * 0.9;
      offsetPxRef.current = clampStepOffset(rawLogical, unitSize);

      if (maybeWrapLive() !== 0) {
        wrappedInGesture = true;
      }
      scheduleDraw();

      const snapThreshold = getSnapThreshold(unitSize, wrappedInGesture);
      const currentLogical = offsetPxRef.current + pendingWrapPxRef.current;
      const isInertiaDust = Math.abs(delta) < 2 && Math.abs(currentLogical) >= snapThreshold;
      if (!isInertiaDust || idleTimer === null) {
        if (idleTimer !== null) window.clearTimeout(idleTimer);
        idleTimer = window.setTimeout(() => {
          idleTimer = null;
          const didWrap = wrappedInGesture;
          wrappedInGesture = false;
          snapToNearestUnit(didWrap, 0);
        }, 90);
      }
    };

    el.addEventListener("wheel", onWheel, { passive: false });
    return () => {
      el.removeEventListener("wheel", onWheel);
      if (idleTimer !== null) window.clearTimeout(idleTimer);
    };
  }, [attachKey, cancelAnimations, clampStepOffset, getUnitSize, getSnapThreshold, maybeWrapLive, scheduleDraw, snapToNearestUnit]);

  // Unified pointer (mouse + touch + pen) 1:1 continuous unit drag.
  const onPointerDown = React.useCallback(
    (e: React.PointerEvent) => {
      if (!enabledRef.current) return;
      if (e.pointerType === "mouse" && e.button !== 0) return;
      const target = e.target as HTMLElement | null;
      if (ignorePointerRef.current?.(target)) return;

      const pointerId = e.pointerId;
      const startX = e.clientX;
      const startY = e.clientY;
      const startTime = Date.now();
      let lockMode: "pending" | "active-x" | "active-y" | "ignored" = "pending";
      let prevClientX = startX;
      let prevClientY = startY;
      let totalDelta = 0;
      let wrappedInGesture = false;

      const cleanup = () => {
        window.removeEventListener("pointermove", handleMove);
        window.removeEventListener("pointerup", handleUp);
        window.removeEventListener("pointercancel", handleCancel);
      };

      const handleMove = (ev: PointerEvent) => {
        if (ev.pointerId !== pointerId) return;
        const dx = ev.clientX - startX;
        const dy = ev.clientY - startY;

        if (lockMode === "pending") {
          if (Math.abs(dx) < 8 && Math.abs(dy) < 8) return;
          if (axisRef.current === "y") {
            if (Math.abs(dy) >= Math.abs(dx)) {
              lockMode = "active-y";
            } else if (crossAxisRef.current) {
              lockMode = "active-x";
            } else {
              lockMode = "ignored";
              cleanup();
              return;
            }
          } else {
            if (Math.abs(dx) > Math.abs(dy) * 1.15) {
              lockMode = "active-x";
            } else {
              lockMode = "ignored";
              cleanup();
              return;
            }
          }
          cancelAnimations(false);
          prevClientX = ev.clientX;
          prevClientY = ev.clientY;
        }

        if (lockMode === "active-x" || lockMode === "active-y") {
          const stepPx = lockMode === "active-y" ? ev.clientY - prevClientY : ev.clientX - prevClientX;
          prevClientX = ev.clientX;
          prevClientY = ev.clientY;
          totalDelta = lockMode === "active-y" ? dy : dx;
          const unitSize = getUnitSize();
          const rawLogical = offsetPxRef.current + pendingWrapPxRef.current + stepPx;
          offsetPxRef.current = clampStepOffset(rawLogical, unitSize);
          if (maybeWrapLive() !== 0) {
            wrappedInGesture = true;
          }
          scheduleDraw();
        }
      };

      const handleUp = (ev: PointerEvent) => {
        if (ev.pointerId !== pointerId) return;
        cleanup();
        if (lockMode !== "active-x" && lockMode !== "active-y") return;
        suppressClickUntilRef.current = Date.now() + 260;
        const elapsed = Date.now() - startTime;
        const quickFlickDir: -1 | 0 | 1 =
          !wrappedInGesture && Math.abs(totalDelta) >= 22 && elapsed < 220 ? (totalDelta < 0 ? 1 : -1) : 0;
        snapToNearestUnit(wrappedInGesture, quickFlickDir);
      };

      const handleCancel = (ev: PointerEvent) => {
        if (ev.pointerId !== pointerId) return;
        cleanup();
        if (lockMode === "active-x" || lockMode === "active-y") snapToNearestUnit(wrappedInGesture, 0);
      };

      window.addEventListener("pointermove", handleMove);
      window.addEventListener("pointerup", handleUp);
      window.addEventListener("pointercancel", handleCancel);
    },
    [cancelAnimations, clampStepOffset, getUnitSize, maybeWrapLive, scheduleDraw, snapToNearestUnit],
  );

  const onClickCapture = React.useCallback((e: React.MouseEvent) => {
    if (Date.now() < suppressClickUntilRef.current) {
      e.preventDefault();
      e.stopPropagation();
    }
  }, []);

  return {
    containerRef,
    viewportRef,
    headerTrackRef,
    allDayTrackRef,
    gridTrackRef,
    slideByUnits,
    onPointerDown,
    onClickCapture,
  };
}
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
  const [weekStartDateKey, setWeekStartDateKey] = React.useState<string>(() => startOfWeekDateKey(todayKey));
  const [monthStartDateKey, setMonthStartDateKey] = React.useState<string>(() => {
    const p = parseDateKey(todayKey);
    return p ? makeDateKey(p.year, p.month, 1) : todayKey;
  });
  const [yearStartQuarter, setYearStartQuarter] = React.useState<{ year: number; month: number }>(() => {
    const p = parseDateKey(todayKey);
    return { year: p?.year ?? nowParts.year, month: 1 };
  });
  const [yearVisibleCols, setYearVisibleCols] = React.useState<number>(4);
  const jumpToDateKey = React.useCallback((dk: string) => {
    setAnchorDateKey(dk);
    setWeekStartDateKey(startOfWeekDateKey(dk));
    const p = parseDateKey(dk);
    if (p) {
      setYearStartQuarter({ year: p.year, month: 1 });
      setMonthStartDateKey(makeDateKey(p.year, p.month, 1));
    }
  }, []);
  const initializedAnchor = React.useRef(false);
  React.useEffect(() => {
    if (!initializedAnchor.current && serverTimeISO) {
      initializedAnchor.current = true;
      jumpToDateKey(todayKey);
    }
  }, [serverTimeISO, todayKey, jumpToDateKey]);

  const anchorParts = parseDateKey(anchorDateKey) ?? {
    year: nowParts.year,
    month: nowParts.month,
    day: nowParts.day,
  };
  const [miniMonth, setMiniMonth] = React.useState<{ year: number; month: number }>({
    year: anchorParts.year,
    month: anchorParts.month,
  });
  const [miniPickerMode, setMiniPickerMode] = React.useState<"days" | "months" | "years">("days");
  const [quickJumpYear, setQuickJumpYear] = React.useState(anchorParts.year);
  const [quickJumpOpen, setQuickJumpOpen] = React.useState(false);
  React.useEffect(() => {
    setMiniMonth({ year: anchorParts.year, month: anchorParts.month });
    setQuickJumpYear(anchorParts.year);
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
  const [expandedOccId, setExpandedOccId] = React.useState<string | null>(null);
  const [expandDrag, setExpandDrag] = React.useState<ExpandDragState | null>(null);
  const [yearDayPopover, setYearDayPopover] = React.useState<{
    dateKey: string;
    left: number;
    top: number;
  } | null>(null);
  const [gridDensity, setGridDensity] = React.useState<"fit" | "comfortable">("fit");
  const [sidebarOpen, setSidebarOpen] = React.useState(true);
  React.useEffect(() => {
    try {
      const saved = window.localStorage.getItem("artex.schedule.calendar.sidebar-open");
      if (saved === "false") setSidebarOpen(false);
    } catch {
      // ignore storage errors
    }
  }, []);
  const toggleSidebar = React.useCallback(() => {
    setSidebarOpen((prev) => {
      const next = !prev;
      try {
        window.localStorage.setItem("artex.schedule.calendar.sidebar-open", next ? "true" : "false");
      } catch {
        // ignore storage errors
      }
      return next;
    });
  }, []);
  const [gridViewportHeight, setGridViewportHeight] = React.useState(0);
  const gridBodyRef = React.useRef<HTMLDivElement>(null);
  const dayColumnsRef = React.useRef<HTMLDivElement>(null);

  React.useEffect(() => {
    if (viewMode !== "week" && viewMode !== "day") return;
    const el = gridBodyRef.current;
    if (!el) return;
    const updateHeight = () => {
      const h = el.clientHeight;
      if (h > 0) setGridViewportHeight(h);
    };
    updateHeight();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(updateHeight);
    ro.observe(el);
    return () => ro.disconnect();
  }, [viewMode]);

  const hourHeight = React.useMemo(() => {
    if (gridDensity === "comfortable") return EXPANDED_HOUR_HEIGHT;
    if (gridViewportHeight <= 0) return 26;
    return Math.max(MIN_FIT_HOUR_HEIGHT, gridViewportHeight / 24);
  }, [gridDensity, gridViewportHeight]);

  // Scroll the week/day time grid near current server hour when in expanded mode.
  React.useEffect(() => {
    if (viewMode !== "week" && viewMode !== "day") return;
    const el = gridBodyRef.current;
    if (!el) return;
    if (gridDensity === "fit") {
      el.scrollTop = 0;
      return;
    }
    const targetHour = Math.max(0, Math.min(18, nowParts.hour >= 6 ? nowParts.hour - 2 : 7));
    el.scrollTop = targetHour * EXPANDED_HOUR_HEIGHT;
  }, [viewMode, gridDensity]); // intentionally run on view/density switch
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

  const monthVisibleCols = 31;
  const monthBufferCols = 31;
  const monthDominantParts = React.useMemo(() => {
    const midKey = addDaysToDateKey(monthStartDateKey, Math.floor(monthVisibleCols / 2));
    return parseDateKey(midKey) ?? anchorParts;
  }, [monthStartDateKey, anchorParts]);

  // Visible date keys for current view (Week uses rolling 7-day window; Month uses rolling 31-day swimlane window).
  const visibleDateKeys = React.useMemo(() => {
    if (viewMode === "day") return [anchorDateKey];
    if (viewMode === "week") return buildRollingDateKeys(weekStartDateKey, 7);
    if (viewMode === "month") return buildRollingDateKeys(monthStartDateKey, monthVisibleCols);
    return [];
  }, [viewMode, anchorDateKey, weekStartDateKey, monthStartDateKey]);

  const timeGridVisibleCols = viewMode === "day" ? 1 : 7;
  const timeGridBufferCols = viewMode === "day" ? 3 : 7;
  const timeGridDateKeys = React.useMemo(() => {
    if (viewMode !== "day" && viewMode !== "week") return [];
    const start = viewMode === "week" ? weekStartDateKey : anchorDateKey;
    return buildRollingDateKeys(
      addDaysToDateKey(start, -timeGridBufferCols),
      timeGridVisibleCols + timeGridBufferCols * 2,
    );
  }, [viewMode, weekStartDateKey, anchorDateKey, timeGridBufferCols, timeGridVisibleCols]);

  const dateFormatters = React.useMemo(
    () => ({
      yearFmt: new Intl.DateTimeFormat(locale, { year: "numeric", timeZone: "UTC" }),
      monthLongFmt: new Intl.DateTimeFormat(locale, { month: "long", timeZone: "UTC" }),
      monthShortFmt: new Intl.DateTimeFormat(locale, { month: "short", timeZone: "UTC" }),
      monthYearLongFmt: new Intl.DateTimeFormat(locale, { year: "numeric", month: "long", timeZone: "UTC" }),
      monthYearShortFmt: new Intl.DateTimeFormat(locale, { year: "numeric", month: "short", timeZone: "UTC" }),
      weekdayShortFmt: new Intl.DateTimeFormat(locale, { weekday: "short", timeZone: "UTC" }),
      dayLongFmt: new Intl.DateTimeFormat(locale, {
        year: "numeric",
        month: "short",
        day: "numeric",
        weekday: "short",
        timeZone: "UTC",
      }),
    }),
    [locale],
  );

  const monthTrackDateKeys = React.useMemo(() => {
    if (viewMode !== "month") return [];
    return buildRollingDateKeys(
      addDaysToDateKey(monthStartDateKey, -monthBufferCols),
      monthVisibleCols + monthBufferCols * 2,
    );
  }, [viewMode, monthStartDateKey]);

  const occurrenceDateKeys = React.useMemo(() => {
    if (viewMode === "day" || viewMode === "week") return timeGridDateKeys;
    if (viewMode === "month") return monthTrackDateKeys;
    return visibleDateKeys;
  }, [viewMode, timeGridDateKeys, monthTrackDateKeys, visibleDateKeys]);

  const occurrences = React.useMemo(
    () =>
      occurrenceDateKeys.length > 0
        ? expandSchedulesForDateKeys(visibleSchedules, occurrenceDateKeys, displayOffset, serverOffset)
        : [],
    [visibleSchedules, occurrenceDateKeys, displayOffset, serverOffset],
  );
  // Mini month calendar: 3 adjacent months [prev, current, next] for continuous horizontal sliding.
  const miniMonthPanes = React.useMemo(() => {
    return [-1, 0, 1].map((delta) => {
      const ym = addYearMonth(miniMonth.year, miniMonth.month, delta);
      return {
        year: ym.year,
        month: ym.month,
        key: `${ym.year}-${ym.month}`,
        keys: buildMonthGridDateKeys(ym.year, ym.month),
      };
    });
  }, [miniMonth.year, miniMonth.month]);

  const miniMonthCountByDay = React.useMemo(() => {
    const seen = new Set<string>();
    const allKeys: string[] = [];
    for (const pane of miniMonthPanes) {
      for (const dk of pane.keys) {
        if (!seen.has(dk)) {
          seen.add(dk);
          allKeys.push(dk);
        }
      }
    }
    const occs = expandSchedulesForDateKeys(visibleSchedules, allKeys, displayOffset, serverOffset);
    const counts = new Map<string, number>();
    for (const o of occs) {
      counts.set(o.dateKey, (counts.get(o.dateKey) ?? 0) + 1);
    }
    return counts;
  }, [visibleSchedules, miniMonthPanes, displayOffset, serverOffset]);

  const yearBufferCols = yearVisibleCols;
  const yearTotalCols = yearVisibleCols + yearBufferCols * 2;
  // Year view: continuous quarter columns (3 months stacked per column), gliding 1 quarter column at a time.
  const yearTrackColumns = React.useMemo(() => {
    if (viewMode !== "year") return [];
    const cols: Array<{
      key: string;
      year: number;
      quarter: number;
      yearLabel: string;
      months: Array<{ year: number; month: number; title: string; keys: string[] }>;
    }> = [];
    const allDaysSet = new Set<string>();
    for (let idx = -yearBufferCols; idx < yearVisibleCols + yearBufferCols; idx++) {
      const qStart = addYearMonth(yearStartQuarter.year, yearStartQuarter.month, idx * 3);
      const quarter = Math.floor((qStart.month - 1) / 3) + 1;
      const months: Array<{ year: number; month: number; title: string; keys: string[] }> = [];
      for (let offset = 0; offset < 3; offset++) {
        const ym = addYearMonth(qStart.year, qStart.month, offset);
        const daysInMonth = new Date(Date.UTC(ym.year, ym.month, 0)).getUTCDate();
        for (let d = 1; d <= daysInMonth; d++) {
          allDaysSet.add(makeDateKey(ym.year, ym.month, d));
        }
        months.push({
          year: ym.year,
          month: ym.month,
          title: dateFormatters.monthLongFmt.format(new Date(Date.UTC(ym.year, ym.month - 1, 15))),
          keys: buildMonthGridDateKeys(ym.year, ym.month),
        });
      }
      cols.push({
        key: `${qStart.year}-Q${quarter}`,
        year: qStart.year,
        quarter,
        yearLabel: dateFormatters.yearFmt.format(new Date(Date.UTC(qStart.year, 0, 15))),
        months,
      });
    }
    const occs = expandSchedulesForDateKeys(visibleSchedules, Array.from(allDaysSet), displayOffset, serverOffset);
    const dayCounts = new Map<string, number>();
    const dayOccurrences = new Map<string, CalendarEventOccurrence[]>();
    const monthScheduleIds = new Map<string, Set<number>>();
    for (const o of occs) {
      dayCounts.set(o.dateKey, (dayCounts.get(o.dateKey) ?? 0) + 1);
      const list = dayOccurrences.get(o.dateKey);
      if (list) list.push(o);
      else dayOccurrences.set(o.dateKey, [o]);
      const p = parseDateKey(o.dateKey);
      if (p) {
        const ymKey = `${p.year}-${p.month}`;
        const set = monthScheduleIds.get(ymKey) ?? new Set<number>();
        set.add(o.scheduleId);
        monthScheduleIds.set(ymKey, set);
      }
    }
    for (const list of dayOccurrences.values()) {
      list.sort((a, b) => {
        const sa = parseClockMinutes(a.schedule.start_time) ?? a.startMin;
        const sb = parseClockMinutes(b.schedule.start_time) ?? b.startMin;
        if (sa !== sb) return sa - sb;
        return a.schedule.name.localeCompare(b.schedule.name);
      });
    }
    return cols.map((col) => ({
      ...col,
      dayCounts,
      dayOccurrences,
      monthScheduleIds,
    }));
  }, [
    viewMode,
    yearStartQuarter.year,
    yearStartQuarter.month,
    yearVisibleCols,
    yearBufferCols,
    visibleSchedules,
    displayOffset,
    serverOffset,
    dateFormatters,
  ]);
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

  // Period header label (e.g. "Nov – Dec 2026", "2026年12月", or "2026年").
  const headerRangeLabel = React.useMemo(() => {
    const fmtMonthYear = (y: number, m: number) =>
      dateFormatters.monthYearShortFmt.format(new Date(Date.UTC(y, m - 1, 15)));
    if (viewMode === "year") {
      const firstY = yearStartQuarter.year;
      const lastYm = addYearMonth(yearStartQuarter.year, yearStartQuarter.month, yearVisibleCols * 3 - 1);
      const firstLabel = dateFormatters.yearFmt.format(new Date(Date.UTC(firstY, 0, 15)));
      if (lastYm.year === firstY) return firstLabel;
      const lastLabel = dateFormatters.yearFmt.format(new Date(Date.UTC(lastYm.year, 0, 15)));
      return `${firstLabel} – ${lastLabel}`;
    }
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
        const m1 = dateFormatters.monthShortFmt.format(new Date(Date.UTC(first.year, first.month - 1, 15)));
        const m2 = dateFormatters.monthShortFmt.format(new Date(Date.UTC(last.year, last.month - 1, 15)));
        return `${m1} – ${m2} ${last.year}`;
      }
    }
    if (viewMode === "month") {
      return dateFormatters.monthYearLongFmt.format(
        new Date(Date.UTC(monthDominantParts.year, monthDominantParts.month - 1, 15)),
      );
    }
    return dateFormatters.monthYearLongFmt.format(new Date(Date.UTC(anchorParts.year, anchorParts.month - 1, 15)));
  }, [
    viewMode,
    yearStartQuarter.year,
    yearStartQuarter.month,
    yearVisibleCols,
    anchorDateKey,
    visibleDateKeys,
    monthDominantParts.year,
    monthDominantParts.month,
    anchorParts.year,
    anchorParts.month,
    dateFormatters,
    formatDateValue,
  ]);

  const shiftTimeGridDays = React.useCallback(
    (deltaDays: number) => {
      if (deltaDays === 0) return;
      setExpandedOccId(null);
      if (viewMode === "week") {
        setWeekStartDateKey((prev) => addDaysToDateKey(prev, deltaDays));
        setAnchorDateKey((prev) => addDaysToDateKey(prev, deltaDays));
      } else {
        setAnchorDateKey((prev) => {
          const next = addDaysToDateKey(prev, deltaDays);
          setWeekStartDateKey(startOfWeekDateKey(next));
          return next;
        });
      }
    },
    [viewMode],
  );

  const shiftMonthDays = React.useCallback((deltaDays: number) => {
    if (deltaDays === 0) return;
    setExpandedOccId(null);
    setMonthStartDateKey((prev) => {
      const next = addDaysToDateKey(prev, deltaDays);
      const mid = parseDateKey(addDaysToDateKey(next, Math.floor(monthVisibleCols / 2)));
      if (mid) {
        const nextAnchor = makeDateKey(mid.year, mid.month, 1);
        setAnchorDateKey(nextAnchor);
        setWeekStartDateKey(startOfWeekDateKey(nextAnchor));
      }
      return next;
    });
  }, []);

  const shiftYearQuarters = React.useCallback((deltaQuarters: number) => {
    if (deltaQuarters === 0) return;
    setExpandedOccId(null);
    setYearDayPopover(null);
    setYearStartQuarter((prev) => {
      const next = addYearMonth(prev.year, prev.month, deltaQuarters * 3);
      const nextAnchor = makeDateKey(next.year, next.month, 1);
      setAnchorDateKey(nextAnchor);
      setWeekStartDateKey(startOfWeekDateKey(nextAnchor));
      setMonthStartDateKey(nextAnchor);
      return next;
    });
  }, []);

  const shiftMiniBySteps = React.useCallback(
    (delta: number) => {
      if (delta === 0) return;
      if (miniPickerMode === "months") {
        setMiniMonth((prev) => ({ year: prev.year + delta, month: prev.month }));
        return;
      }
      if (miniPickerMode === "years") {
        setMiniMonth((prev) => ({ year: prev.year + delta * 12, month: prev.month }));
        return;
      }
      setMiniMonth((prev) => addYearMonth(prev.year, prev.month, delta));
    },
    [miniPickerMode],
  );

  const timeGridSlide = useContinuousTrackSlider({
    enabled: (viewMode === "week" || viewMode === "day") && !dragState && !expandDrag,
    axis: "x",
    attachKey: viewMode === "week" || viewMode === "day" ? viewMode : "",
    visibleUnits: timeGridVisibleCols,
    bufferUnits: timeGridBufferCols,
    trackKey: viewMode === "week" ? weekStartDateKey : anchorDateKey,
    onShiftUnits: shiftTimeGridDays,
    shouldIgnorePointerDown: (target) =>
      Boolean(target?.closest('[data-calendar-event="true"], [data-no-calendar-swipe="true"], input, textarea, select')),
    shouldIgnoreWheel: (target) =>
      Boolean(target?.closest('[data-no-calendar-swipe="true"], input, textarea, select')),
  });

  const setDayColumnsViewportRef = React.useCallback(
    (node: HTMLDivElement | null) => {
      dayColumnsRef.current = node;
      timeGridSlide.viewportRef.current = node;
    },
    [timeGridSlide.viewportRef],
  );

  const monthSlide = useContinuousTrackSlider({
    enabled: viewMode === "month" && !dragState && !expandDrag,
    axis: "x",
    attachKey: viewMode === "month" ? "month" : "",
    visibleUnits: monthVisibleCols,
    bufferUnits: monthBufferCols,
    trackKey: monthStartDateKey,
    onShiftUnits: shiftMonthDays,
    shouldIgnorePointerDown: (target) =>
      Boolean(target?.closest('[data-calendar-event="true"], [data-no-calendar-swipe="true"], input, textarea, select')),
    shouldIgnoreWheel: (target) =>
      Boolean(target?.closest('[data-no-calendar-swipe="true"], input, textarea, select')),
  });

  const yearSlide = useContinuousTrackSlider({
    enabled: viewMode === "year" && !dragState && !expandDrag,
    axis: "x",
    attachKey: viewMode === "year" ? `year-${yearVisibleCols}` : "",
    visibleUnits: yearVisibleCols,
    bufferUnits: yearBufferCols,
    trackKey: `${yearStartQuarter.year}-${yearStartQuarter.month}`,
    onShiftUnits: shiftYearQuarters,
    shouldIgnorePointerDown: (target) =>
      Boolean(target?.closest('[data-calendar-event="true"], [data-no-calendar-swipe="true"], input, textarea, select')),
    shouldIgnoreWheel: (target) =>
      Boolean(target?.closest('[data-no-calendar-swipe="true"], input, textarea, select')),
  });

  const yearViewportNodeRef = React.useRef<HTMLDivElement | null>(null);
  const setYearViewportRef = React.useCallback(
    (node: HTMLDivElement | null) => {
      yearViewportNodeRef.current = node;
      yearSlide.viewportRef.current = node;
    },
    [yearSlide.viewportRef],
  );
  React.useEffect(() => {
    if (viewMode !== "year") return;
    const el = yearViewportNodeRef.current;
    if (!el) return;
    const updateCols = () => {
      const w = el.clientWidth;
      if (w > 0) setYearVisibleCols(w < 640 ? 2 : 4);
    };
    updateCols();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(updateCols);
    ro.observe(el);
    return () => ro.disconnect();
  }, [viewMode]);

  const selectViewMode = React.useCallback(
    (mode: CalendarViewMode) => {
      setExpandedOccId(null);
      setYearDayPopover(null);
      if (mode === "month") {
        const p = parseDateKey(anchorDateKey);
        if (p) setMonthStartDateKey(makeDateKey(p.year, p.month, 1));
      } else if (mode === "year") {
        const p = parseDateKey(anchorDateKey);
        if (p) {
          setYearStartQuarter({ year: p.year, month: 1 });
        }
      } else if (mode === "week") {
        setWeekStartDateKey(startOfWeekDateKey(anchorDateKey));
      }
      setViewMode(mode);
    },
    [anchorDateKey],
  );

  const navigatePeriod = React.useCallback(
    (dir: -1 | 1) => {
      if (viewMode === "week") {
        timeGridSlide.slideByUnits(dir * 7);
      } else if (viewMode === "day") {
        timeGridSlide.slideByUnits(dir);
      } else if (viewMode === "month") {
        const target = addYearMonth(monthDominantParts.year, monthDominantParts.month, dir);
        const targetFirst = makeDateKey(target.year, target.month, 1);
        const curMs = Date.parse(`${monthStartDateKey}T00:00:00Z`);
        const nextMs = Date.parse(`${targetFirst}T00:00:00Z`);
        const deltaDays = Math.round((nextMs - curMs) / 86_400_000);
        monthSlide.slideByUnits(deltaDays || dir * 30);
      } else if (viewMode === "year") {
        yearSlide.slideByUnits(dir * yearVisibleCols);
      }
    },
    [
      viewMode,
      timeGridSlide.slideByUnits,
      monthSlide.slideByUnits,
      yearSlide.slideByUnits,
      monthDominantParts.year,
      monthDominantParts.month,
      monthStartDateKey,
      yearVisibleCols,
    ],
  );

  const timeGridTotalCols = timeGridVisibleCols + timeGridBufferCols * 2;
  const timeGridTrackStyle = React.useMemo<React.CSSProperties>(
    () => ({
      width: `${(timeGridTotalCols / timeGridVisibleCols) * 100}%`,
      gridTemplateColumns: `repeat(${timeGridTotalCols}, minmax(0, 1fr))`,
    }),
    [timeGridTotalCols, timeGridVisibleCols],
  );
  const yearTrackStyle = React.useMemo<React.CSSProperties>(
    () => ({
      width: `${(yearTotalCols / yearVisibleCols) * 100}%`,
      gridTemplateColumns: `repeat(${yearTotalCols}, minmax(0, 1fr))`,
    }),
    [yearTotalCols, yearVisibleCols],
  );
  const threePaneTrackStyle = React.useMemo<React.CSSProperties>(
    () => ({
      width: "300%",
      gridTemplateColumns: "repeat(3, minmax(0, 1fr))",
    }),
    [],
  );

  const miniSlide = useContinuousTrackSlider({
    enabled: sidebarOpen,
    axis: "x",
    attachKey: miniPickerMode,
    visibleUnits: 1,
    bufferUnits: 1,
    trackKey: `${miniPickerMode}:${miniMonth.year}-${miniMonth.month}`,
    onShiftUnits: shiftMiniBySteps,
    shouldIgnorePointerDown: (target) => Boolean(target?.closest('[data-no-calendar-swipe="true"], input, textarea, select')),
    shouldIgnoreWheel: (target) => Boolean(target?.closest('[data-no-calendar-swipe="true"], input, textarea, select')),
  });
  const shiftMiniPeriod = miniSlide.slideByUnits;
  // Keyboard Left/Right arrows navigate period; Escape collapses inline expanded card.
  React.useEffect(() => {
    if (viewMode === "list" || selectedOccurrence) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      const target = e.target as HTMLElement | null;
      if (
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable)
      ) {
        return;
      }
      if (e.key === "Escape" && yearDayPopover) {
        e.preventDefault();
        setYearDayPopover(null);
        return;
      }
      if (e.key === "Escape" && expandedOccId) {
        e.preventDefault();
        setExpandedOccId(null);
        return;
      }
      if (e.key === "ArrowLeft") {
        e.preventDefault();
        navigatePeriod(-1);
      } else if (e.key === "ArrowRight") {
        e.preventDefault();
        navigatePeriod(1);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [viewMode, selectedOccurrence, expandedOccId, yearDayPopover, navigatePeriod]);

  React.useEffect(() => {
    if (!yearDayPopover) return;
    const onPointerDown = (e: PointerEvent) => {
      const target = e.target as HTMLElement | null;
      if (target?.closest('[data-year-day-popover="true"], [data-year-day-cell="true"]')) return;
      setYearDayPopover(null);
    };
    window.addEventListener("pointerdown", onPointerDown);
    return () => window.removeEventListener("pointerdown", onPointerDown);
  }, [yearDayPopover]);
  const miniYearBlockStart = Math.floor(miniMonth.year / 12) * 12;
  const shortMonthNames = React.useMemo(
    () =>
      Array.from({ length: 12 }, (_, idx) =>
        dateFormatters.monthShortFmt.format(new Date(Date.UTC(2026, idx, 15))),
      ),
    [dateFormatters],
  );

  // Pull-down / pull-up handle to expand or collapse inline schedule details (never modifies schedule times).
  React.useEffect(() => {
    if (!expandDrag) return;
    const handleMove = (e: PointerEvent) => {
      const dy = e.clientY - expandDrag.originY;
      setExpandDrag((prev) => (prev ? { ...prev, deltaY: dy } : null));
    };
    const handleUp = (e: PointerEvent) => {
      const dy = e.clientY - expandDrag.originY;
      const { occId, wasExpanded } = expandDrag;
      setExpandDrag(null);
      if (Math.abs(dy) < 6) {
        setExpandedOccId((prev) => (prev === occId ? null : occId));
        return;
      }
      if (!wasExpanded && dy >= 24) {
        setExpandedOccId(occId);
      } else if (wasExpanded && dy <= -24) {
        setExpandedOccId(null);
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
  }, [expandDrag]);

  // Drag-to-move handler for Week/Day grid event card bodies.
  React.useEffect(() => {
    if (!dragState) return;
    const handleMove = (e: PointerEvent) => {
      const dx = e.clientX - dragState.originClientX;
      const dy = e.clientY - dragState.originClientY;
      const moved = dragState.moved || Math.abs(dx) > 4 || Math.abs(dy) > 4;
      const deltaMinutes = Math.round(((dy / hourHeight) * 60) / 15) * 15;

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

    const handleCancel = () => setDragState(null);
    window.addEventListener("pointermove", handleMove);
    window.addEventListener("pointerup", handleUp, { once: true });
    window.addEventListener("pointercancel", handleCancel, { once: true });
    return () => {
      window.removeEventListener("pointermove", handleMove);
      window.removeEventListener("pointerup", handleUp);
      window.removeEventListener("pointercancel", handleCancel);
    };
  }, [dragState, viewMode, visibleDateKeys, displayOffset, serverOffset, onQuickUpdateSchedule, hourHeight]);
  // Keep selectedOccurrence synced if schedule refreshes.
  const activeSelectedSchedule = React.useMemo(() => {
    if (!selectedOccurrence) return null;
    return schedules.find((s) => s.id === selectedOccurrence.scheduleId) ?? null;
  }, [selectedOccurrence, schedules]);

  const gmtLabel = formatGMTOffset(displayOffset);
  const liveClockStr = `${String(nowParts.hour).padStart(2, "0")}:${String(nowParts.minute).padStart(2, "0")}`;
  const miniMonthTitle = React.useMemo(
    () => dateFormatters.monthYearLongFmt.format(new Date(Date.UTC(miniMonth.year, miniMonth.month - 1, 15))),
    [dateFormatters, miniMonth.year, miniMonth.month],
  );

  // Group occurrences by dateKey for O(1) lookups across Month, Week and Day views.
  const occurrencesByDate = React.useMemo(() => {
    const map = new Map<string, CalendarEventOccurrence[]>();
    for (const ev of occurrences) {
      const list = map.get(ev.dateKey) ?? [];
      list.push(ev);
      map.set(ev.dateKey, list);
    }
    return map;
  }, [occurrences]);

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
    <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background lg:flex-row">
      {/* Left Sidebar: Search + Mini Month Calendar + Status Filters + Up Next */}
      <aside
        aria-hidden={!sidebarOpen}
        className={cn(
          "shrink-0 overflow-hidden bg-muted/15 transition-[width,max-height,opacity] duration-200 ease-out",
          sidebarOpen
            ? "max-h-60 w-full border-b opacity-100 lg:max-h-none lg:w-56 lg:border-r lg:border-b-0 xl:w-60"
            : "pointer-events-none max-h-0 w-full border-b-0 opacity-0 lg:max-h-none lg:w-0 lg:border-r-0",
        )}
      >
        <div
          className={cn(
            "flex h-full max-h-60 w-full flex-col gap-3 overflow-y-auto p-3 transition-transform duration-200 ease-out lg:max-h-none lg:w-56 xl:w-60",
            sidebarOpen ? "translate-x-0" : "-translate-x-2",
          )}
        >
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

        {/* Mini Month / Year Calendar (supports smooth horizontal swipe + drill-down 年/月/日) */}
        <div
          ref={miniSlide.containerRef}
          className="space-y-2 overflow-hidden overscroll-x-contain touch-pan-y select-none"
          title={translate("schedule.calendar.swipeHint")}
          onPointerDown={miniSlide.onPointerDown}
          onClickCapture={miniSlide.onClickCapture}
        >
          <div className="flex items-center justify-between px-1" data-no-calendar-swipe="true">
            <button
              type="button"
              title={translate("schedule.calendar.yearPickerHint")}
              onClick={() =>
                setMiniPickerMode((prev) => (prev === "days" ? "months" : prev === "months" ? "years" : "days"))
              }
              className="rounded px-1 py-0.5 font-semibold text-xs transition-colors hover:bg-accent"
            >
              {miniPickerMode === "days"
                ? miniMonthTitle
                : miniPickerMode === "months"
                  ? dateFormatters.yearFmt.format(new Date(Date.UTC(miniMonth.year, 0, 15)))
                  : `${miniYearBlockStart} – ${miniYearBlockStart + 11}`}
            </button>
            <div className="flex items-center gap-0.5">
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={translate("schedule.calendar.prevMonth")}
                onClick={() => shiftMiniPeriod(-1)}
              >
                <ChevronLeft className="size-3.5" />
              </Button>
              <Button
                type="button"
                size="icon-xs"
                variant="ghost"
                aria-label={translate("schedule.calendar.nextMonth")}
                onClick={() => shiftMiniPeriod(1)}
              >
                <ChevronRight className="size-3.5" />
              </Button>
            </div>
          </div>
          {miniPickerMode === "days" ? (
            <div className="grid grid-cols-7 text-center text-[10px] font-medium text-muted-foreground">
              {[1, 2, 3, 4, 5, 6, 7].map((wd) => (
                <div key={wd} className="py-1">
                  {translate(`schedule.calendar.weekdayShort.${wd}`)}
                </div>
              ))}
            </div>
          ) : null}
          <div className="overflow-hidden">
            <div ref={miniSlide.gridTrackRef} className="grid will-change-transform" style={threePaneTrackStyle}>
              {miniPickerMode === "years"
                ? [-1, 0, 1].map((delta) => {
                    const blockStart = miniYearBlockStart + delta * 12;
                    return (
                      <div key={blockStart} className="grid grid-cols-3 gap-1 pt-1">
                        {Array.from({ length: 12 }, (_, idx) => {
                          const y = blockStart + idx;
                          const isCurrent = y === nowParts.year;
                          const isSelected = y === miniMonth.year;
                          return (
                            <button
                              key={y}
                              type="button"
                              onClick={() => {
                                setMiniMonth((prev) => ({ year: y, month: prev.month }));
                                jumpToDateKey(makeDateKey(y, miniMonth.month, 1));
                                setMiniPickerMode("months");
                              }}
                              className={cn(
                                "rounded-md py-1.5 font-medium text-xs transition-colors",
                                isCurrent && "bg-blue-600 text-white hover:bg-blue-700",
                                !isCurrent && isSelected && "bg-accent text-foreground ring-1 ring-border",
                                !isCurrent && !isSelected && "hover:bg-accent/70",
                              )}
                            >
                              {y}
                            </button>
                          );
                        })}
                      </div>
                    );
                  })
                : miniPickerMode === "months"
                  ? [-1, 0, 1].map((delta) => {
                      const paneYear = miniMonth.year + delta;
                      return (
                        <div key={paneYear} className="grid grid-cols-3 gap-1 pt-1">
                          {shortMonthNames.map((label, idx) => {
                            const m = idx + 1;
                            const isCurrent = paneYear === nowParts.year && m === nowParts.month;
                            const isSelected = paneYear === anchorParts.year && m === anchorParts.month;
                            return (
                              <button
                                key={m}
                                type="button"
                                onClick={() => {
                                  setMiniMonth({ year: paneYear, month: m });
                                  jumpToDateKey(makeDateKey(paneYear, m, 1));
                                  setMiniPickerMode("days");
                                  if (viewMode === "list") setViewMode("month");
                                }}
                                className={cn(
                                  "rounded-md py-1.5 font-medium text-xs transition-colors",
                                  isCurrent && "bg-blue-600 text-white hover:bg-blue-700",
                                  !isCurrent && isSelected && "bg-accent text-foreground ring-1 ring-border",
                                  !isCurrent && !isSelected && "hover:bg-accent/70",
                                )}
                              >
                                {label}
                              </button>
                            );
                          })}
                        </div>
                      );
                    })
                  : miniMonthPanes.map((pane) => (
                      <div key={pane.key} className="grid grid-cols-7 gap-y-0.5 text-center text-xs">
                        {pane.keys.map((dk) => {
                          const p = parseDateKey(dk);
                          const inMonth = p?.month === pane.month;
                          const isToday = dk === todayKey;
                          const isSelected = dk === anchorDateKey;
                          const dayCount = miniMonthCountByDay.get(dk) ?? 0;
                          return (
                            <button
                              key={dk}
                              type="button"
                              title={dayCount > 0 ? translate("schedule.calendar.dayEventCount", { count: dayCount }) : undefined}
                              onClick={() => {
                                jumpToDateKey(dk);
                                if (viewMode === "list" || viewMode === "year") setViewMode("day");
                              }}
                              className={cn(
                                "mx-auto flex size-7 items-center justify-center rounded-full text-[11px] transition-colors",
                                !inMonth && "text-muted-foreground/45",
                                isToday && "bg-blue-600 font-semibold text-white hover:bg-blue-700",
                                !isToday && isSelected && "bg-accent font-semibold text-foreground ring-1 ring-border",
                                !isToday && !isSelected && "hover:bg-accent/70",
                              )}
                            >
                              {p?.day}
                            </button>
                          );
                        })}
                      </div>
                    ))}
            </div>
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
                  title={translate(`schedule.statusHint.${st}`)}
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
                      jumpToDateKey(nextZoned.dateKey);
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
        </div>
      </aside>

      {/* Main Right Area */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden">
        {/* Top Toolbar */}
        <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-background px-3 py-2">
          <div className="flex items-center gap-2">
            <Button
              type="button"
              size="icon-sm"
              variant="outline"
              aria-label={translate(
                sidebarOpen ? "schedule.calendar.collapseSidebar" : "schedule.calendar.expandSidebar",
              )}
              aria-expanded={sidebarOpen}
              title={translate(
                sidebarOpen ? "schedule.calendar.collapseSidebar" : "schedule.calendar.expandSidebar",
              )}
              className="h-8 w-8 shrink-0 rounded-md"
              onClick={toggleSidebar}
            >
              {sidebarOpen ? <PanelLeftClose className="size-4" /> : <PanelLeftOpen className="size-4" />}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="outline"
              className="h-8 rounded-md px-3 text-xs font-medium"
              onClick={() => jumpToDateKey(todayKey)}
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
            <Popover open={quickJumpOpen} onOpenChange={setQuickJumpOpen}>
              <PopoverTrigger asChild>
                <button
                  type="button"
                  title={translate("schedule.calendar.yearPickerHint")}
                  className="rounded-md px-2 py-1 font-semibold text-base tracking-tight transition-colors hover:bg-accent"
                >
                  {headerRangeLabel}
                </button>
              </PopoverTrigger>
              <PopoverContent align="start" className="w-64 space-y-3 p-3">
                <div className="flex items-center justify-between">
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={translate("schedule.calendar.prevYear")}
                    onClick={() => setQuickJumpYear((y) => y - 1)}
                  >
                    <ChevronLeft className="size-3.5" />
                  </Button>
                  <button
                    type="button"
                    className="rounded px-2 py-0.5 font-semibold text-sm hover:bg-accent"
                    onClick={() => {
                      jumpToDateKey(makeDateKey(quickJumpYear, anchorParts.month, 1));
                      setViewMode("year");
                      setQuickJumpOpen(false);
                    }}
                  >
                    {dateFormatters.yearFmt.format(new Date(Date.UTC(quickJumpYear, 0, 15)))}
                  </button>
                  <Button
                    type="button"
                    size="icon-xs"
                    variant="ghost"
                    aria-label={translate("schedule.calendar.nextYear")}
                    onClick={() => setQuickJumpYear((y) => y + 1)}
                  >
                    <ChevronRight className="size-3.5" />
                  </Button>
                </div>
                <div className="grid grid-cols-3 gap-1">
                  {shortMonthNames.map((label, idx) => {
                    const m = idx + 1;
                    const isSelected = quickJumpYear === anchorParts.year && m === anchorParts.month;
                    return (
                      <button
                        key={m}
                        type="button"
                        onClick={() => {
                          jumpToDateKey(makeDateKey(quickJumpYear, m, 1));
                          if (viewMode === "year" || viewMode === "list") setViewMode("month");
                          setQuickJumpOpen(false);
                        }}
                        className={cn(
                          "rounded-md py-1.5 font-medium text-xs transition-colors",
                          isSelected ? "bg-blue-600 text-white" : "hover:bg-accent",
                        )}
                      >
                        {label}
                      </button>
                    );
                  })}
                </div>
                <div className="space-y-1 border-t pt-2">
                  <div className="text-[11px] font-medium text-muted-foreground">
                    {translate("schedule.calendar.jumpDate")}
                  </div>
                  <Input
                    type="date"
                    value={anchorDateKey}
                    onChange={(e) => {
                      if (e.target.value) {
                        jumpToDateKey(e.target.value);
                        setQuickJumpOpen(false);
                      }
                    }}
                    className="h-8 font-mono text-xs"
                  />
                </div>
              </PopoverContent>
            </Popover>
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
                    if (e.target.value) jumpToDateKey(e.target.value);
                  }}
                  className="h-8 font-mono text-xs"
                />
              </PopoverContent>
            </Popover>

            {/* Auto-fit vs Expanded grid height toggle (Day/Week views) */}
            {viewMode === "day" || viewMode === "week" ? (
              <div className="flex items-center rounded-full border bg-muted/40 p-0.5 text-[11px]">
                <button
                  type="button"
                  onClick={() => setGridDensity("fit")}
                  className={cn(
                    "rounded-full px-2 py-1 font-medium transition-colors",
                    gridDensity === "fit"
                      ? "bg-background text-foreground shadow-xs"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {translate("schedule.calendar.densityFit")}
                </button>
                <button
                  type="button"
                  onClick={() => setGridDensity("comfortable")}
                  className={cn(
                    "rounded-full px-2 py-1 font-medium transition-colors",
                    gridDensity === "comfortable"
                      ? "bg-background text-foreground shadow-xs"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {translate("schedule.calendar.densityExpand")}
                </button>
              </div>
            ) : null}

            {/* View mode segmented control */}
            <div className="flex items-center rounded-full border bg-muted/40 p-0.5 text-xs">
              {(["day", "week", "month", "year", "list"] as CalendarViewMode[]).map((mode) => (
                <button
                  key={mode}
                  type="button"
                  onClick={() => selectViewMode(mode)}
                  className={cn(
                    "rounded-full px-2.5 py-1 font-medium transition-colors",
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
              className="h-8 rounded-full bg-blue-600 px-3 text-xs text-white hover:bg-blue-700"
              onClick={onCreateNew}
            >
              <Plus className="mr-1 size-3.5" />
              {translate("schedule.create")}
            </Button>
          </div>
        </div>

        {/* Main Content Body (continuous unit-by-unit track viewports; keyed per viewMode to prevent DOM/transform reuse) */}
        {viewMode === "list" ? (
          <div key="list" className="flex-1 overflow-auto p-4">{listViewContent}</div>
        ) : viewMode === "year" && yearTrackColumns.length > 0 ? (
          /* Year View: continuous quarter columns (3 months per column) gliding 1 column at a time horizontally */
          <div
            key="year"
            ref={yearSlide.containerRef}
            onPointerDown={yearSlide.onPointerDown}
            onClickCapture={yearSlide.onClickCapture}
            className="relative flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden overscroll-x-contain touch-pan-y select-none"
          >
            <div ref={setYearViewportRef} className="relative min-h-0 min-w-0 flex-1 overflow-y-auto overflow-x-hidden">
              <div
                ref={yearSlide.gridTrackRef}
                className="grid h-full min-h-[612px] will-change-transform"
                style={yearTrackStyle}
              >
                {yearTrackColumns.map((col, colIdx) => {
                  const isFirstVisible = colIdx === yearBufferCols;
                  const showYearAccent = col.quarter === 1 || isFirstVisible;
                  return (
                    <div
                      key={col.key}
                      className={cn(
                        "flex h-full min-h-0 flex-col border-r p-2.5 last:border-r-0",
                        col.quarter === 1 && "border-l-2 border-l-blue-500/30",
                      )}
                    >
                      <div className="mb-2 flex shrink-0 items-center justify-between gap-1.5 px-0.5">
                        <span
                          className={cn(
                            "font-semibold text-xs",
                            showYearAccent ? "text-foreground" : "text-muted-foreground",
                          )}
                        >
                          {col.yearLabel}
                        </span>
                        <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                          Q{col.quarter}
                        </span>
                      </div>
                      <div className="grid min-h-0 flex-1 grid-rows-3 gap-2.5">
                        {col.months.map(({ year: my, month: m, title: monthTitle, keys: monthKeys }) => {
                          const monthSchedCount = col.monthScheduleIds.get(`${my}-${m}`)?.size ?? 0;
                          return (
                            <div key={`${my}-${m}`} className="flex min-h-0 flex-col rounded-lg border bg-card p-2">
                              <div className="mb-1 flex shrink-0 items-center justify-between gap-2 px-0.5">
                                <button
                                  type="button"
                                  onClick={() => {
                                    jumpToDateKey(makeDateKey(my, m, 1));
                                    selectViewMode("month");
                                  }}
                                  className="rounded px-1 py-0.5 font-semibold text-xs transition-colors hover:bg-accent"
                                >
                                  {monthTitle}
                                </button>
                                {monthSchedCount > 0 ? (
                                  <span className="rounded-full bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground">
                                    {translate("schedule.calendar.monthSchedulesCount", { count: monthSchedCount })}
                                  </span>
                                ) : null}
                              </div>
                              <div className="grid shrink-0 grid-cols-7 text-center text-[10px] font-medium text-muted-foreground">
                                {[1, 2, 3, 4, 5, 6, 7].map((wd) => (
                                  <div key={wd} className="py-0.5">
                                    {translate(`schedule.calendar.weekdayShort.${wd}`)}
                                  </div>
                                ))}
                              </div>
                              <div className="grid min-h-0 flex-1 grid-cols-7 grid-rows-6 place-items-center text-center text-xs">
                                {monthKeys.map((dk) => {
                                  const p = parseDateKey(dk);
                                  const inMonth = p?.month === m;
                                  const isToday = dk === todayKey;
                                  const isSelected = dk === (yearDayPopover?.dateKey ?? anchorDateKey);
                                  const dayCount = inMonth ? (col.dayCounts.get(dk) ?? 0) : 0;
                                  const dayTitle =
                                    dayCount > 0
                                      ? `${translate("schedule.calendar.dayEventCount", { count: dayCount })} · ${translate("schedule.year.dayHint")}`
                                      : translate("schedule.year.dayHint");
                                  return (
                                    <button
                                      key={dk}
                                      type="button"
                                      data-year-day-cell="true"
                                      title={dayTitle}
                                      onClick={(e) => {
                                        setAnchorDateKey(dk);
                                        if (yearDayPopover?.dateKey === dk) {
                                          setYearDayPopover(null);
                                          return;
                                        }
                                        const rect = e.currentTarget.getBoundingClientRect();
                                        const cardW = 304;
                                        const cardH = 330;
                                        const vw = window.innerWidth;
                                        const vh = window.innerHeight;
                                        const rawLeft =
                                          rect.right + 10 + cardW <= vw - 12
                                            ? rect.right + 10
                                            : rect.left - cardW - 10;
                                        const left = Math.max(12, Math.min(rawLeft, vw - cardW - 12));
                                        const top = Math.max(12, Math.min(rect.top - 16, vh - cardH - 12));
                                        setYearDayPopover({ dateKey: dk, left, top });
                                      }}
                                      onDoubleClick={() => {
                                        setYearDayPopover(null);
                                        jumpToDateKey(dk);
                                        selectViewMode("day");
                                      }}
                                      className={cn(
                                        "flex aspect-square h-[calc(100%-2px)] max-h-8 min-h-5 items-center justify-center rounded-full text-[11px] transition-colors",
                                        !inMonth && "text-muted-foreground/30",
                                        isToday && "bg-blue-600 font-semibold text-white hover:bg-blue-700",
                                        !isToday &&
                                          isSelected &&
                                          "bg-accent font-semibold text-foreground ring-1 ring-blue-500/60",
                                        !isToday &&
                                          !isSelected &&
                                          inMonth &&
                                          dayCount > 0 &&
                                          "bg-blue-50 font-medium text-blue-700 hover:bg-blue-100 dark:bg-blue-950/50 dark:text-blue-300 dark:hover:bg-blue-900/60",
                                        !isToday && !isSelected && (!inMonth || dayCount === 0) && "hover:bg-accent/70",
                                      )}
                                    >
                                      {p?.day}
                                    </button>
                                  );
                                })}
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  );
                })}
              </div>
            </div>

            {/* Floating Day Agenda Popover for Year view */}
            {yearDayPopover && (() => {
              const dk = yearDayPopover.dateKey;
              const p = parseDateKey(dk);
              const dayDate = p ? new Date(Date.UTC(p.year, p.month - 1, p.day)) : null;
              const dayOccs = yearTrackColumns[0]?.dayOccurrences.get(dk) ?? [];
              const isTodayPop = dk === todayKey;
              return (
                <div
                  data-year-day-popover="true"
                  data-no-calendar-swipe="true"
                  style={{ left: `${yearDayPopover.left}px`, top: `${yearDayPopover.top}px` }}
                  className="fixed z-40 flex w-[304px] max-h-[330px] flex-col overflow-hidden rounded-xl border bg-popover/98 text-popover-foreground shadow-xl ring-1 ring-border/60 backdrop-blur-xs"
                >
                  <div className="flex items-center justify-between gap-2 border-b px-3 py-2.5">
                    <div className="flex min-w-0 items-center gap-1.5">
                      <span className="truncate font-semibold text-xs">
                        {dayDate ? dateFormatters.dayLongFmt.format(dayDate) : dk}
                      </span>
                      {isTodayPop ? (
                        <span className="shrink-0 rounded-full bg-blue-600 px-1.5 py-0.5 font-medium text-[9px] text-white">
                          {translate("schedule.calendar.today")}
                        </span>
                      ) : null}
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      {dayOccs.length > 0 ? (
                        <span className="rounded-full bg-muted px-1.5 py-0.5 font-mono text-[10px] text-muted-foreground tabular-nums">
                          {translate("schedule.calendar.monthSchedulesCount", { count: dayOccs.length })}
                        </span>
                      ) : null}
                      <Button
                        type="button"
                        size="icon-xs"
                        variant="ghost"
                        className="size-6"
                        onClick={() => setYearDayPopover(null)}
                      >
                        <XIcon className="size-3.5" />
                      </Button>
                    </div>
                  </div>

                  <div className="min-h-0 flex-1 overflow-y-auto p-2">
                    {dayOccs.length === 0 ? (
                      <div className="py-6 text-center text-muted-foreground text-xs">
                        {translate("schedule.year.dayEmpty")}
                      </div>
                    ) : (
                      <div className="space-y-1">
                        {dayOccs.map((occ) => {
                          const st = STATUS_STYLE[occ.schedule.status] ?? STATUS_STYLE.waiting;
                          return (
                            <button
                              key={occ.id}
                              type="button"
                              onClick={() => {
                                setYearDayPopover(null);
                                setPopoverTimelineOpen(false);
                                setSelectedOccurrence(occ);
                              }}
                              className="flex w-full items-center gap-2 rounded-lg border border-transparent px-2 py-1.5 text-left transition-colors hover:border-border/70 hover:bg-muted/50"
                            >
                              <span className={cn("size-2 shrink-0 rounded-full", st.dot)} />
                              <div className="min-w-0 flex-1">
                                <div className="truncate font-medium text-xs leading-tight">{occ.schedule.name}</div>
                                <div className="mt-0.5 flex items-center gap-1.5 font-mono text-[10px] text-muted-foreground tabular-nums">
                                  <span>{occ.displayTimeRange}</span>
                                  <span>·</span>
                                  <span className="truncate">{statusText(occ.schedule)}</span>
                                </div>
                              </div>
                              <ChevronRight className="size-3.5 shrink-0 text-muted-foreground/60" />
                            </button>
                          );
                        })}
                      </div>
                    )}
                  </div>

                  <div className="flex items-center justify-between gap-1.5 border-t bg-muted/20 px-2.5 py-2">
                    <div className="flex items-center gap-1">
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        className="h-6 px-2 text-[11px]"
                        onClick={() => {
                          setYearDayPopover(null);
                          jumpToDateKey(dk);
                          selectViewMode("day");
                        }}
                      >
                        {translate("schedule.year.openDayView")}
                      </Button>
                      <Button
                        type="button"
                        size="xs"
                        variant="outline"
                        className="h-6 px-2 text-[11px]"
                        onClick={() => {
                          setYearDayPopover(null);
                          jumpToDateKey(dk);
                          selectViewMode("month");
                        }}
                      >
                        {translate("schedule.year.openMonthView")}
                      </Button>
                    </div>
                    <Button
                      type="button"
                      size="xs"
                      className="h-6 rounded-full bg-blue-600 px-2.5 text-[11px] text-white hover:bg-blue-700"
                      onClick={() => {
                        setYearDayPopover(null);
                        onCreateAtSlot(dk, 9 * 60, 10 * 60);
                      }}
                    >
                      <Plus className="mr-0.5 size-3" />
                      {translate("schedule.year.quickCreate")}
                    </Button>
                  </div>
                </div>
              );
            })()}
          </div>
        ) : viewMode === "month" ? (
          <MonthSwimlaneView
            slide={monthSlide}
            trackDateKeys={monthTrackDateKeys}
            visibleStartIdx={monthBufferCols}
            visibleCount={monthVisibleCols}
            dominantMonth={{ year: monthDominantParts.year, month: monthDominantParts.month }}
            monthShortFmt={dateFormatters.monthShortFmt}
            todayKey={todayKey}
            anchorDateKey={anchorDateKey}
            schedules={visibleSchedules}
            occurrences={occurrences}
            taskById={taskById}
            proxyPool={proxyPool}
            selectedOccurrenceId={selectedOccurrence?.id ?? null}
            onSelectOccurrence={(occ) => {
              setPopoverTimelineOpen(false);
              setSelectedOccurrence(occ);
            }}
            onSelectDay={(dk) => {
              jumpToDateKey(dk);
              selectViewMode("day");
            }}
            onCreateAtSlot={onCreateAtSlot}
            onEdit={onEdit}
            onAction={onAction}
          />
        ) : (
          /* Week & Day Time Grid View: 64px time axis stays fixed while adjacent day columns glide smoothly */
          <div
            key={viewMode}
            ref={timeGridSlide.containerRef}
            onPointerDown={timeGridSlide.onPointerDown}
            onClickCapture={timeGridSlide.onClickCapture}
            className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden overscroll-x-contain touch-pan-y select-none"
          >
            {/* Sticky Day Column Headers */}
            <div
              className="grid shrink-0 border-b bg-background"
              style={{ gridTemplateColumns: "64px minmax(0, 1fr)" }}
            >
              <div className="flex items-end justify-end border-r px-1.5 py-1.5 font-mono text-[10px] whitespace-nowrap text-muted-foreground">
                {gmtLabel}
              </div>
              <div className="min-w-0 overflow-hidden">
                <div
                  ref={timeGridSlide.headerTrackRef}
                  className="grid will-change-transform"
                  style={timeGridTrackStyle}
                >
                  {timeGridDateKeys.map((dk) => {
                    const p = parseDateKey(dk);
                    const isToday = dk === todayKey;
                    const d = p ? new Date(Date.UTC(p.year, p.month - 1, p.day)) : new Date();
                    const wdShort = dateFormatters.weekdayShortFmt.format(d);
                    return (
                      <div
                        key={dk}
                        className="flex items-center justify-center gap-1.5 border-r py-1.5 text-sm last:border-r-0"
                      >
                        <span className={cn("text-xs", isToday ? "font-semibold text-blue-600" : "text-muted-foreground")}>
                          {wdShort}
                        </span>
                        <button
                          type="button"
                          onClick={() => {
                            jumpToDateKey(dk);
                            if (viewMode === "week") selectViewMode("day");
                          }}
                          className={cn(
                            "flex size-7 items-center justify-center rounded-full text-sm font-semibold transition-colors",
                            isToday ? "bg-blue-600 text-white" : "hover:bg-accent",
                          )}
                        >
                          {p?.day}
                        </button>
                        {viewMode === "day" && p ? (
                          <span className="text-xs text-muted-foreground">
                            {dateFormatters.monthYearShortFmt.format(d)}
                          </span>
                        ) : null}
                      </div>
                    );
                  })}
                </div>
              </div>
            </div>

            {/* All-day / Continuous strip */}
            <div
              className="grid shrink-0 border-b bg-muted/10"
              style={{ gridTemplateColumns: "64px minmax(0, 1fr)" }}
            >
              <div className="flex items-center justify-end border-r px-1.5 py-1 text-[10px] whitespace-nowrap text-muted-foreground">
                {translate("schedule.calendar.allDayShort")}
              </div>
              <div className="min-w-0 overflow-hidden">
                <div
                  ref={timeGridSlide.allDayTrackRef}
                  className="grid will-change-transform"
                  style={timeGridTrackStyle}
                >
                  {timeGridDateKeys.map((dk) => {
                    const pills = allDayByDate.get(dk) ?? [];
                    return (
                      <div key={dk} className="min-h-7 space-y-1 border-r p-1 last:border-r-0">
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
              </div>
            </div>

            {/* Scrollable 24-hour Grid */}
            <div ref={gridBodyRef} className="relative min-h-0 flex-1 overflow-y-auto overflow-x-hidden">
              <div
                className="relative grid"
                style={{
                  height: `${24 * hourHeight}px`,
                  gridTemplateColumns: `64px minmax(0, 1fr)`,
                }}
              >
                {/* Left Time Gutter */}
                <div className="relative border-r bg-background/60 select-none">
                  {Array.from({ length: 24 }, (_, hour) => (
                    <div
                      key={hour}
                      className="relative pr-1.5 text-right font-mono text-[10px] text-muted-foreground"
                      style={{ height: `${hourHeight}px` }}
                    >
                      {hour > 0 && (hourHeight >= 25 || hour % 2 === 0) ? (
                        <span className="relative -top-2">{formatHourGutter(hour, isEn)}</span>
                      ) : null}
                    </div>
                  ))}
                  {/* Red Current-Time Pill on Gutter */}
                  {visibleDateKeys.includes(todayKey) ? (
                    <div
                      title={translate("schedule.calendar.currentTimeTooltip", { time: liveClockStr })}
                      className="pointer-events-none absolute inset-x-1 z-20 -translate-y-1/2 rounded-full bg-rose-500 px-1 py-px text-center font-mono text-[9px] font-semibold text-white shadow-xs"
                      style={{ top: `${(nowMinutes / 60) * hourHeight}px` }}
                    >
                      {liveClockStr}
                    </div>
                  ) : null}
                </div>

                {/* Day Columns Viewport (clipped at left time gutter) */}
                <div ref={setDayColumnsViewportRef} className="relative min-w-0 overflow-hidden">
                  <div
                    ref={timeGridSlide.gridTrackRef}
                    className="relative grid h-full will-change-transform"
                    style={timeGridTrackStyle}
                  >
                  {timeGridDateKeys.map((dk, colIdx) => {
                    const visibleIdx = colIdx - timeGridBufferCols;
                    const isToday = dk === todayKey;
                    const dayTimed = timedByDate.get(dk) ?? [];
                    const positioned = layoutDayTimedEvents(dayTimed);

                    return (
                      <div key={dk} className="relative border-r last:border-r-0">
                        {/* Hourly clickable background slots */}
                        {Array.from({ length: 24 }, (_, hour) => (
                          <div
                            key={hour}
                            onClick={() => {
                              if (expandedOccId) {
                                setExpandedOccId(null);
                                return;
                              }
                              onCreateAtSlot(dk, hour * 60, Math.min(1440, (hour + 1) * 60));
                            }}
                            className="cursor-crosshair border-b border-border/50 transition-colors hover:bg-blue-50/40 dark:hover:bg-blue-950/20"
                            style={{ height: `${hourHeight}px` }}
                          />
                        ))}

                        {/* Red Current-Time Line with Leading Dot on Today */}
                        {isToday ? (
                          <div
                            title={translate("schedule.calendar.currentTimeTooltip", { time: liveClockStr })}
                            className="pointer-events-none absolute inset-x-0 z-20 flex items-center"
                            style={{ top: `${(nowMinutes / 60) * hourHeight}px` }}
                          >
                            <span className="-ml-1 size-2 rounded-full bg-rose-500" />
                            <div className="h-[1.5px] flex-1 bg-rose-500" />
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
                          const topPx = (startM / 60) * hourHeight;
                          const baseHeightPx = Math.max(22, ((endM - startM) / 60) * hourHeight - 2);
                          const widthPct = 100 / ev.colCount;
                          const leftPct = ev.col * widthPct;
                          const st = STATUS_STYLE[ev.schedule.status] ?? STATUS_STYLE.waiting;
                          const canDrag = !ev.isContinuedFromPrev && !ev.isContinuesToNext;

                          const isExpanded = expandedOccId === ev.id;
                          const isPullingThis = expandDrag?.occId === ev.id;
                          const pullExtra =
                            isPullingThis && !expandDrag.wasExpanded
                              ? Math.max(0, Math.min(220, expandDrag.deltaY))
                              : 0;
                          const pullShrink =
                            isPullingThis && expandDrag.wasExpanded
                              ? Math.max(0, Math.min(180, -expandDrag.deltaY))
                              : 0;
                          const showInlineDetails = isExpanded || pullExtra >= 18;
                          const nearGridBottom = topPx + 220 > 24 * hourHeight;
                          const cardHeightPx = isPullingThis
                            ? expandDrag.wasExpanded
                              ? Math.max(baseHeightPx, 210 - pullShrink)
                              : baseHeightPx + pullExtra
                            : baseHeightPx;
                          const durationMins = Math.max(0, ev.endMin - ev.startMin);
                          const linkedTasks = ev.schedule.task_ids.map((id) => ({ id, task: taskById.get(id) }));

                          const anchorRight = timeGridVisibleCols > 1 && visibleIdx >= timeGridVisibleCols - 2;
                          const cardStyle: React.CSSProperties = showInlineDetails
                            ? {
                                ...(nearGridBottom && isExpanded && !isPullingThis
                                  ? { bottom: "4px" }
                                  : { top: `${topPx}px` }),
                                ...(isPullingThis
                                  ? { height: `${cardHeightPx}px` }
                                  : { minHeight: `${Math.max(baseHeightPx, 176)}px`, maxHeight: "300px" }),
                                ...(anchorRight
                                  ? { right: "2px" }
                                  : { left: ev.colCount > 1 ? "2px" : `calc(${leftPct}% + 2px)` }),
                                width: ev.colCount > 1 ? "calc(100% - 4px)" : `calc(${widthPct}% - 4px)`,
                                minWidth: "220px",
                              }
                            : {
                                top: `${topPx}px`,
                                height: `${cardHeightPx}px`,
                                left: `calc(${leftPct}% + 2px)`,
                                width: `calc(${widthPct}% - 4px)`,
                              };

                          return (
                            <div
                              key={ev.id}
                              data-calendar-event="true"
                              onPointerDown={(e) => {
                                if (e.button !== 0) return;
                                e.stopPropagation();
                                if (showInlineDetails) return;
                                if (!canDrag) {
                                  setPopoverTimelineOpen(false);
                                  setSelectedOccurrence(ev);
                                  return;
                                }
                                setDragState({
                                  occurrence: ev,
                                  originClientX: e.clientX,
                                  originClientY: e.clientY,
                                  originDayIndex: colIdx,
                                  previewDateKey: dk,
                                  previewStartMin: ev.startMin,
                                  previewEndMin: ev.endMin,
                                  moved: false,
                                });
                              }}
                              title={showInlineDetails ? undefined : `${ev.schedule.name} · ${ev.displayTimeRange}`}
                              style={cardStyle}
                              className={cn(
                                "group absolute flex select-none flex-col overflow-hidden rounded-md border text-left shadow-[0_1px_2px_rgba(0,0,0,0.04)]",
                                showInlineDetails
                                  ? "z-30 bg-popover/98 px-2.5 pt-2 pb-4 text-popover-foreground shadow-lg ring-1 ring-border/80 backdrop-blur-xs"
                                  : cn(
                                      "z-10 transition-shadow",
                                      cardHeightPx < 30 ? "justify-center px-1.5 py-0" : "px-2 pt-1 pb-2.5",
                                      st.card,
                                      canDrag ? "cursor-grab active:cursor-grabbing" : "cursor-pointer",
                                    ),
                                selectedOccurrence?.id === ev.id && st.cardSelected,
                                isBeingDragged && "z-30 shadow-lg opacity-95",
                              )}
                            >
                              {showInlineDetails ? (
                                <div className="flex min-h-0 flex-1 flex-col gap-1.5 overflow-y-auto pr-0.5 text-[11px]">
                                  {/* Header: status + full title */}
                                  <div className="flex items-start justify-between gap-1.5">
                                    <div className="min-w-0">
                                      <div className="flex items-center gap-1.5">
                                        <span className={cn("size-2 shrink-0 rounded-full", st.dot)} />
                                        <span className="font-semibold text-xs leading-snug break-words">
                                          {ev.schedule.name}
                                        </span>
                                      </div>
                                    </div>
                                    <Badge variant="outline" className={cn("h-4 shrink-0 px-1.5 text-[10px]", st.pill)}>
                                      {statusText(ev.schedule)}
                                    </Badge>
                                  </div>

                                  {/* Time window, duration & rule */}
                                  <div className="flex flex-wrap items-center gap-1 font-mono text-[10px] text-muted-foreground">
                                    <span>{ev.displayTimeRange}</span>
                                    {durationMins > 0 ? (
                                      <span>· {formatDurationBadge(durationMins, translate)}</span>
                                    ) : null}
                                  </div>
                                  <div className="flex flex-wrap items-center gap-1.5 text-[10px] text-muted-foreground">
                                    <span>{windowLabel(ev.schedule)}</span>
                                    <span>·</span>
                                    <span>{timezoneLabel(ev.schedule)}</span>
                                  </div>

                                  {/* Proxy route if configured */}
                                  {ev.schedule.proxy_mode && ev.schedule.proxy_mode !== "inherit" ? (
                                    <div className="flex items-center gap-1 text-[10px] text-muted-foreground">
                                      <RouteIcon className="size-3 shrink-0" />
                                      <span className="truncate font-mono">
                                        {formatProxyRouteSummary(
                                          {
                                            mode: ev.schedule.proxy_mode,
                                            proxy_pool_id: ev.schedule.proxy_pool_id,
                                            proxy_url: ev.schedule.proxy_url,
                                            effective_proxy: ev.schedule.effective_proxy,
                                          },
                                          isEn,
                                          proxyPool,
                                        )}
                                      </span>
                                    </div>
                                  ) : null}

                                  {/* Remark */}
                                  {ev.schedule.remark ? (
                                    <p className="rounded bg-muted/40 px-1.5 py-1 text-[10px] leading-relaxed text-muted-foreground">
                                      {ev.schedule.remark}
                                    </p>
                                  ) : null}

                                  {/* Linked tasks */}
                                  <div className="space-y-0.5 border-t pt-1">
                                    <div className="flex items-center gap-1 text-[10px] font-medium text-muted-foreground">
                                      <ListChecksIcon className="size-3" />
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
                                            onPointerDown={(e) => e.stopPropagation()}
                                            className="flex items-center justify-between gap-1 rounded px-1 py-0.5 text-[10px] hover:bg-muted"
                                          >
                                            <span className="truncate font-medium">
                                              #{id} {task?.name?.trim() || task?.description || ""}
                                            </span>
                                            {task?.status ? (
                                              <span className="shrink-0 text-[9px] text-muted-foreground">
                                                {task.status}
                                              </span>
                                            ) : null}
                                          </Link>
                                        ))}
                                      </div>
                                    ) : null}
                                  </div>

                                  {/* Quick inline actions */}
                                  <div
                                    className="mt-auto flex flex-wrap items-center gap-1 border-t pt-1.5"
                                    onPointerDown={(e) => e.stopPropagation()}
                                  >
                                    <Button
                                      type="button"
                                      size="xs"
                                      className="h-6 rounded-full bg-blue-600 px-2 text-[10px] text-white hover:bg-blue-700"
                                      onClick={() => void onAction(ev.schedule.id, "run")}
                                    >
                                      <Zap className="mr-0.5 size-3" />
                                      {translate("schedule.runNow")}
                                    </Button>
                                    <Button
                                      type="button"
                                      size="xs"
                                      variant="outline"
                                      className="h-6 rounded-full px-2 text-[10px]"
                                      onClick={() =>
                                        void onAction(ev.schedule.id, ev.schedule.enabled ? "pause" : "resume")
                                      }
                                    >
                                      {ev.schedule.enabled ? (
                                        <Pause className="mr-0.5 size-3" />
                                      ) : (
                                        <Play className="mr-0.5 size-3" />
                                      )}
                                      {ev.schedule.enabled ? translate("schedule.pause") : translate("schedule.enable")}
                                    </Button>
                                    <Button
                                      type="button"
                                      size="xs"
                                      variant="ghost"
                                      className="h-6 px-1.5 text-[10px]"
                                      onClick={() => {
                                        setExpandedOccId(null);
                                        onEdit(ev.schedule);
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
                                        setExpandedOccId(null);
                                        setPopoverTimelineOpen(false);
                                        setSelectedOccurrence(ev);
                                      }}
                                    >
                                      <HistoryIcon className="mr-0.5 size-3" />
                                      {translate("schedule.calendar.fullDetails")}
                                    </Button>
                                  </div>
                                </div>
                              ) : (
                                <>
                                  {cardHeightPx < 30 ? (
                                    <div className="flex min-w-0 items-center gap-1 text-[11px] leading-tight">
                                      <span className="truncate font-semibold">{ev.schedule.name}</span>
                                      <span className="ml-auto shrink-0 font-mono text-[9px] opacity-75">
                                        {isBeingDragged ? formatMinutesAsClock(startM) : ev.schedule.start_time.slice(0, 5)}
                                      </span>
                                    </div>
                                  ) : (
                                    <>
                                      <div className="truncate font-semibold text-xs leading-tight">{ev.schedule.name}</div>
                                      <div className="truncate font-mono text-[10px] opacity-80">
                                        {isBeingDragged
                                          ? `${formatMinutesAsClock(startM)} - ${formatMinutesAsClock(endM)}`
                                          : ev.displayTimeRange}
                                      </div>
                                    </>
                                  )}
                                  {cardHeightPx >= 52 && ev.schedule.task_ids.length > 0 ? (
                                    <div className="mt-auto truncate text-[10px] opacity-75">
                                      {ev.schedule.task_ids.map((id) => `#${id}`).join(", ")}
                                    </div>
                                  ) : null}
                                </>
                              )}

                              {/* Bottom pull-to-expand / collapse handle (inspect details without editing time) */}
                              <div
                                role="button"
                                tabIndex={-1}
                                aria-expanded={showInlineDetails}
                                title={
                                  showInlineDetails
                                    ? translate("schedule.calendar.collapseDetails")
                                    : translate("schedule.calendar.expandDetails")
                                }
                                onPointerDown={(e) => {
                                  if (e.button !== 0) return;
                                  e.stopPropagation();
                                  setExpandDrag({
                                    occId: ev.id,
                                    originY: e.clientY,
                                    deltaY: 0,
                                    wasExpanded: isExpanded,
                                  });
                                }}
                                className={cn(
                                  "absolute inset-x-0 bottom-0 flex h-3.5 cursor-ns-resize items-center justify-center gap-1 transition-opacity",
                                  showInlineDetails
                                    ? "border-t bg-muted/40 opacity-100 hover:bg-muted/70"
                                    : "opacity-45 group-hover:opacity-100",
                                )}
                              >
                                <span className="h-0.5 w-6 rounded-full bg-current opacity-50" />
                                {showInlineDetails ? (
                                  <ChevronUp className="size-2.5 opacity-60" />
                                ) : (
                                  <ChevronDown className="hidden size-2.5 opacity-60 group-hover:block" />
                                )}
                              </div>
                            </div>
                          );
                        })}

                        {/* Render drag ghost when dragged into another column */}
                        {dragState &&
                        dragState.previewDateKey === dk &&
                        dragState.occurrence.dateKey !== dk ? (
                          <div
                            style={{
                              top: `${(dragState.previewStartMin / 60) * hourHeight}px`,
                              height: `${Math.max(20, ((dragState.previewEndMin - dragState.previewStartMin) / 60) * hourHeight - 2)}px`,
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
