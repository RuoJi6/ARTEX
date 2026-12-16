import type { ScheduleInput } from "./api";
import type { TaskSchedule } from "./types";

export type CalendarViewMode = "day" | "week" | "month" | "year" | "list";
export type CalendarClockMode = "server" | "beijing" | "local";

export interface ZonedDateParts {
  year: number;
  month: number; // 1..12
  day: number; // 1..31
  weekday: number; // 1=Mon .. 7=Sun
  hour: number; // 0..23
  minute: number; // 0..59
  dateKey: string; // YYYY-MM-DD
}

export interface CalendarEventOccurrence {
  id: string;
  scheduleId: number;
  schedule: TaskSchedule;
  dateKey: string; // YYYY-MM-DD in displayed timezone
  startMin: number; // 0..1440
  endMin: number; // 0..1440
  allDay: boolean;
  isContinuedFromPrev?: boolean;
  isContinuesToNext?: boolean;
  sourceWeekday?: number; // original weekday (1..7) for weekly drag updates
  displayTimeRange: string;
}

export interface PositionedCalendarEvent extends CalendarEventOccurrence {
  col: number;
  colCount: number;
}

export function pad2(n: number): string {
  return String(Math.floor(Math.abs(n))).padStart(2, "0");
}

export function makeDateKey(year: number, month: number, day: number): string {
  return `${year}-${pad2(month)}-${pad2(day)}`;
}

export function parseDateKey(dateKey: string): { year: number; month: number; day: number } | null {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(dateKey.trim());
  if (!m) return null;
  return { year: Number(m[1]), month: Number(m[2]), day: Number(m[3]) };
}

export function addDaysToDateKey(dateKey: string, deltaDays: number): string {
  const p = parseDateKey(dateKey);
  if (!p) return dateKey;
  const d = new Date(Date.UTC(p.year, p.month - 1, p.day + deltaDays));
  return makeDateKey(d.getUTCFullYear(), d.getUTCMonth() + 1, d.getUTCDate());
}

export function weekdayOfDateKey(dateKey: string): number {
  const p = parseDateKey(dateKey);
  if (!p) return 1;
  const day = new Date(Date.UTC(p.year, p.month - 1, p.day)).getUTCDay();
  return day === 0 ? 7 : day;
}

export function toZonedParts(utcMs: number, offsetMinutes: number): ZonedDateParts {
  const d = new Date(utcMs + offsetMinutes * 60_000);
  const year = d.getUTCFullYear();
  const month = d.getUTCMonth() + 1;
  const day = d.getUTCDate();
  const rawWd = d.getUTCDay();
  const weekday = rawWd === 0 ? 7 : rawWd;
  const hour = d.getUTCHours();
  const minute = d.getUTCMinutes();
  return {
    year,
    month,
    day,
    weekday,
    hour,
    minute,
    dateKey: makeDateKey(year, month, day),
  };
}

export function formatGMTOffset(offsetMinutes: number): string {
  if (offsetMinutes === 0) return "UTC";
  const sign = offsetMinutes > 0 ? "+" : "-";
  const abs = Math.abs(offsetMinutes);
  const h = Math.floor(abs / 60);
  const m = abs % 60;
  return m === 0 ? `GMT${sign}${h}` : `GMT${sign}${h}:${pad2(m)}`;
}

export function resolveDisplayOffsetMinutes(
  clockMode: CalendarClockMode,
  serverOffsetMinutes: number | null,
): number {
  const localOffset = -new Date().getTimezoneOffset();
  if (clockMode === "beijing") return 480;
  if (clockMode === "local") return localOffset;
  return serverOffsetMinutes ?? localOffset;
}

export function parseClockMinutes(clock?: string): number | null {
  if (!clock) return null;
  const trimmed = clock.trim();
  if (trimmed === "24:00" || trimmed === "24:00:00") return 1440;
  const m = /^(\d{1,2}):(\d{2})/.exec(trimmed);
  if (!m) return null;
  const h = Number(m[1]);
  const min = Number(m[2]);
  if (Number.isNaN(h) || Number.isNaN(min) || h < 0 || h > 24 || min < 0 || min > 59) return null;
  return Math.min(1440, h * 60 + min);
}

export function formatMinutesAsClock(totalMinutes: number): string {
  const clamped = Math.max(0, Math.min(1440, Math.round(totalMinutes)));
  if (clamped === 1440) return "24:00";
  const h = Math.floor(clamped / 60);
  const m = clamped % 60;
  return `${pad2(h)}:${pad2(m)}`;
}

export function startOfWeekDateKey(dateKey: string): string {
  const wd = weekdayOfDateKey(dateKey);
  return addDaysToDateKey(dateKey, -(wd - 1));
}

export function buildRollingDateKeys(startDateKey: string, count: number): string[] {
  return Array.from({ length: Math.max(0, count) }, (_, i) => addDaysToDateKey(startDateKey, i));
}

export function buildWeekDateKeys(anchorDateKey: string): string[] {
  return buildRollingDateKeys(startOfWeekDateKey(anchorDateKey), 7);
}

export function buildMonthGridDateKeys(year: number, month: number): string[] {
  const firstOfMonth = makeDateKey(year, month, 1);
  const firstMonday = startOfWeekDateKey(firstOfMonth);
  return Array.from({ length: 42 }, (_, i) => addDaysToDateKey(firstMonday, i));
}

function scheduleOwnOffsetMinutes(item: TaskSchedule, serverOffsetMinutes: number): number {
  if (item.timezone_mode === "beijing") return 480;
  return serverOffsetMinutes;
}

function emitShiftedTimedInterval(
  out: CalendarEventOccurrence[],
  schedule: TaskSchedule,
  baseDateKey: string,
  startMinInScheduleTZ: number,
  endMinInScheduleTZ: number, // may exceed 1440 for cross-midnight
  shiftMinutes: number,
  visibleSet: Set<string>,
  sourceWeekday?: number,
) {
  const absStart = startMinInScheduleTZ + shiftMinutes;
  const absEnd = endMinInScheduleTZ + shiftMinutes;
  const startDayShift = Math.floor(absStart / 1440);
  const endDayShift = Math.floor((absEnd - 1) / 1440);

  const labelStart = formatMinutesAsClock(((absStart % 1440) + 1440) % 1440);
  const rawEndMod = ((absEnd % 1440) + 1440) % 1440;
  const labelEnd = rawEndMod === 0 ? "24:00" : formatMinutesAsClock(rawEndMod);
  const displayTimeRange = `${labelStart} - ${labelEnd}`;

  for (let dShift = startDayShift; dShift <= endDayShift; dShift++) {
    const dk = addDaysToDateKey(baseDateKey, dShift);
    if (!visibleSet.has(dk)) continue;
    const segStart = Math.max(dShift * 1440, absStart) - dShift * 1440;
    const segEnd = Math.min((dShift + 1) * 1440, absEnd) - dShift * 1440;
    if (segEnd <= segStart) continue;
    out.push({
      id: `${schedule.id}:${dk}:${segStart}:${segEnd}`,
      scheduleId: schedule.id,
      schedule,
      dateKey: dk,
      startMin: segStart,
      endMin: segEnd,
      allDay: false,
      isContinuedFromPrev: dShift > startDayShift,
      isContinuesToNext: dShift < endDayShift,
      sourceWeekday,
      displayTimeRange,
    });
  }
}

/**
 * Expands TaskSchedule rules (weekly / once / cross-midnight / open-ended) into
 * concrete occurrences for the requested visible date keys in the chosen display timezone.
 */
export function expandSchedulesForDateKeys(
  schedules: TaskSchedule[],
  visibleDateKeys: string[],
  displayOffsetMinutes: number,
  serverOffsetMinutes: number,
): CalendarEventOccurrence[] {
  if (!visibleDateKeys.length || !schedules.length) return [];
  const visibleSet = new Set(visibleDateKeys);
  const sorted = [...visibleDateKeys].sort((a, b) => a.localeCompare(b));
  const minDate = addDaysToDateKey(sorted[0], -1);
  const maxDate = addDaysToDateKey(sorted[sorted.length - 1], 1);

  const scanDays: string[] = [];
  let cur = minDate;
  for (let guard = 0; guard < 420 && cur <= maxDate; guard++) {
    scanDays.push(cur);
    cur = addDaysToDateKey(cur, 1);
  }

  const out: CalendarEventOccurrence[] = [];
  for (const item of schedules) {
    const startMin = parseClockMinutes(item.start_time) ?? 0;
    const endMin = parseClockMinutes(item.end_time);
    const ownOffset = scheduleOwnOffsetMinutes(item, serverOffsetMinutes);
    const shiftMin = displayOffsetMinutes - ownOffset;

    if (item.schedule_type === "weekly") {
      const wdSet = new Set(item.weekdays ?? []);
      if (wdSet.size === 0) continue;
      for (const dk of scanDays) {
        const wd = weekdayOfDateKey(dk);
        if (!wdSet.has(wd)) continue;
        if (endMin === null) {
          // Open-ended continuous schedule -> render in All day strip on each scheduled weekday.
          const shiftedStart = startMin + shiftMin;
          const dayShift = Math.floor(shiftedStart / 1440);
          const targetDK = addDaysToDateKey(dk, dayShift);
          if (!visibleSet.has(targetDK)) continue;
          const clock = formatMinutesAsClock(((shiftedStart % 1440) + 1440) % 1440);
          out.push({
            id: `${item.id}:${targetDK}:allday`,
            scheduleId: item.id,
            schedule: item,
            dateKey: targetDK,
            startMin: 0,
            endMin: 1440,
            allDay: true,
            sourceWeekday: wd,
            displayTimeRange: `${clock} →`,
          });
        } else {
          const effEnd = endMin <= startMin ? endMin + 1440 : endMin;
          emitShiftedTimedInterval(out, item, dk, startMin, effEnd, shiftMin, visibleSet, wd);
        }
      }
      continue;
    }

    // schedule_type === "once"
    if (!item.run_date) continue;
    if (item.end_date && item.end_date > item.run_date) {
      // Multi-day once schedule -> render in All day strip across run_date..end_date.
      let d = item.run_date;
      for (let guard = 0; guard < 120 && d <= item.end_date; guard++) {
        if (visibleSet.has(d)) {
          const startClock = formatMinutesAsClock(startMin);
          const endClock = endMin !== null ? formatMinutesAsClock(endMin) : "24:00";
          out.push({
            id: `${item.id}:${d}:multiday`,
            scheduleId: item.id,
            schedule: item,
            dateKey: d,
            startMin: 0,
            endMin: 1440,
            allDay: true,
            isContinuedFromPrev: d > item.run_date,
            isContinuesToNext: d < item.end_date,
            displayTimeRange: `${startClock} - ${endClock}`,
          });
        }
        d = addDaysToDateKey(d, 1);
      }
      continue;
    }

    if (endMin === null) {
      const shiftedStart = startMin + shiftMin;
      const dayShift = Math.floor(shiftedStart / 1440);
      const targetDK = addDaysToDateKey(item.run_date, dayShift);
      if (visibleSet.has(targetDK)) {
        const clock = formatMinutesAsClock(((shiftedStart % 1440) + 1440) % 1440);
        out.push({
          id: `${item.id}:${targetDK}:once-open`,
          scheduleId: item.id,
          schedule: item,
          dateKey: targetDK,
          startMin: 0,
          endMin: 1440,
          allDay: true,
          displayTimeRange: `${clock} →`,
        });
      }
    } else {
      const effEnd = endMin <= startMin ? endMin + 1440 : endMin;
      emitShiftedTimedInterval(out, item, item.run_date, startMin, effEnd, shiftMin, visibleSet);
    }
  }

  return out;
}

/**
 * Assigns side-by-side column indices for overlapping timed events within a single day.
 */
export function layoutDayTimedEvents(events: CalendarEventOccurrence[]): PositionedCalendarEvent[] {
  const timed = events
    .filter((e) => !e.allDay)
    .sort((a, b) => a.startMin - b.startMin || b.endMin - a.endMin || a.scheduleId - b.scheduleId);
  if (timed.length === 0) return [];

  // Group into connected overlap clusters so column counts stay local.
  const clusters: CalendarEventOccurrence[][] = [];
  let currentCluster: CalendarEventOccurrence[] = [];
  let clusterEnd = -1;
  for (const ev of timed) {
    if (currentCluster.length === 0 || ev.startMin < clusterEnd) {
      currentCluster.push(ev);
      clusterEnd = Math.max(clusterEnd, ev.endMin);
    } else {
      clusters.push(currentCluster);
      currentCluster = [ev];
      clusterEnd = ev.endMin;
    }
  }
  if (currentCluster.length > 0) clusters.push(currentCluster);

  const result: PositionedCalendarEvent[] = [];
  for (const cluster of clusters) {
    const colEnds: number[] = [];
    const placed: Array<{ ev: CalendarEventOccurrence; col: number }> = [];
    for (const ev of cluster) {
      let col = colEnds.findIndex((end) => end <= ev.startMin);
      if (col === -1) {
        col = colEnds.length;
        colEnds.push(ev.endMin);
      } else {
        colEnds[col] = ev.endMin;
      }
      placed.push({ ev, col });
    }
    const colCount = Math.max(1, colEnds.length);
    for (const p of placed) {
      result.push({ ...p.ev, col: p.col, colCount });
    }
  }
  return result;
}

/**
 * Builds an updated ScheduleInput after dragging/resizing a timed occurrence in the UI.
 */
export function buildScheduleInputFromDrag(
  occurrence: CalendarEventOccurrence,
  newDateKey: string,
  newStartMinInDisplayTZ: number,
  newEndMinInDisplayTZ: number,
  displayOffsetMinutes: number,
  serverOffsetMinutes: number,
): ScheduleInput {
  const item = occurrence.schedule;
  const ownOffset = scheduleOwnOffsetMinutes(item, serverOffsetMinutes);
  const reverseShift = ownOffset - displayOffsetMinutes;

  const clampedStart = Math.max(0, Math.min(1425, Math.round(newStartMinInDisplayTZ / 15) * 15));
  const clampedEnd = Math.max(clampedStart + 15, Math.min(1440, Math.round(newEndMinInDisplayTZ / 15) * 15));

  const ownStartAbs = clampedStart + reverseShift;
  const ownEndAbs = clampedEnd + reverseShift;
  const dayShift = Math.floor(ownStartAbs / 1440);
  const ownStartMod = ((ownStartAbs % 1440) + 1440) % 1440;
  const ownEndRel = ownEndAbs - dayShift * 1440;
  const ownEndClock = ownEndRel === 1440 ? "24:00" : formatMinutesAsClock(((ownEndRel % 1440) + 1440) % 1440);
  const targetDateKey = addDaysToDateKey(newDateKey, dayShift);

  let weekdays = [...(item.weekdays ?? [])];
  if (item.schedule_type === "weekly" && newDateKey !== occurrence.dateKey && occurrence.sourceWeekday) {
    const newWd = weekdayOfDateKey(targetDateKey);
    const filtered = weekdays.filter((w) => w !== occurrence.sourceWeekday);
    if (!filtered.includes(newWd)) filtered.push(newWd);
    weekdays = filtered.sort((a, b) => a - b);
  }

  return {
    name: item.name,
    enabled: item.enabled,
    timezone_mode: item.timezone_mode,
    schedule_type: item.schedule_type,
    run_date: item.schedule_type === "once" ? targetDateKey : item.run_date,
    end_date: item.schedule_type === "once" ? "" : item.end_date,
    weekdays: item.schedule_type === "weekly" ? weekdays : [],
    start_time: formatMinutesAsClock(ownStartMod),
    end_time: ownEndClock,
    start_immediately: item.start_immediately,
    proxy_mode: item.proxy_mode ?? "inherit",
    proxy_pool_id: item.proxy_pool_id ?? "",
    proxy_url: item.proxy_url ?? "",
    task_ids: item.task_ids,
  };
}
