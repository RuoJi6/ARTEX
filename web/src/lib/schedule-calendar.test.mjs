import assert from "node:assert/strict";
import test from "node:test";
import {
  buildRollingDateKeys,
  buildScheduleInputFromDrag,
  buildWeekDateKeys,
  expandSchedulesForDateKeys,
  formatGMTOffset,
  layoutDayTimedEvents,
  toZonedParts,
} from "./schedule-calendar.ts";

test("server timezone offset formatting and zoned parts stay deterministic", () => {
  assert.equal(formatGMTOffset(480), "GMT+8");
  assert.equal(formatGMTOffset(330), "GMT+5:30");
  assert.equal(formatGMTOffset(0), "UTC");
  const utcMs = Date.UTC(2026, 11, 2, 16, 15, 0); // 2026-12-02T16:15:00Z -> 2026-12-03 00:15 GMT+8
  const bj = toZonedParts(utcMs, 480);
  assert.equal(bj.dateKey, "2026-12-03");
  assert.equal(bj.hour, 0);
  assert.equal(bj.minute, 15);
  assert.equal(bj.weekday, 4); // Thursday
});

test("weekly, cross-midnight, open-ended, and timezone shift expansion work accurately", () => {
  const weekKeys = buildWeekDateKeys("2026-12-02"); // Mon 2026-11-30 .. Sun 2026-12-06
  assert.equal(weekKeys[0], "2026-11-30");
  assert.equal(weekKeys[6], "2026-12-06");
  const rolling = buildRollingDateKeys("2026-12-01", 7);
  assert.equal(rolling[0], "2026-12-01");
  assert.equal(rolling[6], "2026-12-07");

  const schedules = [
    {
      id: 1,
      name: "Nightly cross-midnight",
      enabled: true,
      timezone_mode: "beijing",
      schedule_type: "weekly",
      weekdays: [1], // Monday
      start_time: "22:00:00",
      end_time: "02:00:00",
      start_immediately: false,
      status: "waiting",
      task_ids: [10],
    },
    {
      id: 2,
      name: "Open continuous",
      enabled: true,
      timezone_mode: "beijing",
      schedule_type: "weekly",
      weekdays: [3], // Wednesday
      start_time: "09:00:00",
      end_time: "",
      start_immediately: false,
      status: "running",
      task_ids: [11],
    },
  ];

  const occs = expandSchedulesForDateKeys(schedules, weekKeys, 480, 480);
  const seg1 = occs.filter((o) => o.scheduleId === 1);
  assert.equal(seg1.length, 2);
  assert.equal(seg1[0].dateKey, "2026-11-30");
  assert.equal(seg1[0].startMin, 22 * 60);
  assert.equal(seg1[0].endMin, 24 * 60);
  assert.equal(seg1[1].dateKey, "2026-12-01");
  assert.equal(seg1[1].startMin, 0);
  assert.equal(seg1[1].endMin, 2 * 60);

  const openOcc = occs.filter((o) => o.scheduleId === 2);
  assert.equal(openOcc.length, 1);
  assert.equal(openOcc[0].allDay, true);
  assert.equal(openOcc[0].dateKey, "2026-12-02");

  // Full-year expansion (365 days) must include December, not stop at 60 days.
  const yearDays = buildRollingDateKeys("2026-01-01", 365);
  const yearOccs = expandSchedulesForDateKeys([schedules[1]], yearDays, 480, 480);
  assert.ok(yearOccs.some((o) => o.dateKey.startsWith("2026-12-")));
});

test("overlap layout and drag/resize schedule update preserve timezone and weekday", () => {
  const baseSchedule = {
    id: 7,
    name: "Design crit",
    enabled: true,
    timezone_mode: "beijing",
    schedule_type: "weekly",
    weekdays: [3],
    start_time: "16:00:00",
    end_time: "17:00:00",
    start_immediately: false,
    status: "waiting",
    proxy_mode: "pool",
    task_ids: [5],
  };
  const occs = expandSchedulesForDateKeys(
    [
      baseSchedule,
      { ...baseSchedule, id: 8, name: "Overlap", start_time: "16:30:00", end_time: "17:30:00" },
    ],
    ["2026-12-02"],
    480,
    480,
  );
  const laid = layoutDayTimedEvents(occs);
  assert.equal(laid.length, 2);
  assert.equal(laid[0].colCount, 2);
  assert.notEqual(laid[0].col, laid[1].col);

  // Resize from 16:00-17:00 to 16:00-17:45 and move to Thursday 2026-12-03
  const updated = buildScheduleInputFromDrag(occs[0], "2026-12-03", 16 * 60, 17 * 60 + 45, 480, 480);
  assert.equal(updated.start_time, "16:00");
  assert.equal(updated.end_time, "17:45");
  assert.deepEqual(updated.weekdays, [4]);
  assert.equal(updated.proxy_mode, "pool");
});
