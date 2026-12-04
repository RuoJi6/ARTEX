"use client";

import * as React from "react";

import { getLocalStorageValue, setLocalStorageValue } from "@/lib/local-storage.client";

// 列表页 / 工作台页面的「视图状态」—— 页码、每页条数、展开项、搜索词、筛选、当前标签页
// —— 都只活在组件 state 里。而离开一个列表页再回来必然重新挂载：详情页的返回是
// `<Link>` push 而不是 `router.back()`，Next 的动态路由 staleTime 为 0，回到列表就是一次
// 全新挂载（浏览器刷新同理）。于是「翻到第 3 页、展开某个分组、看一条详情、返回」
// 之后页码与展开状态全丢，用户每次都要重来一遍。
//
// 这里把这类状态按 key 落到 localStorage，把「回到进入前的状态」做成所有页面共用的一套
// 机制，而不是让每个页面各写一份 useEffect（写漏一个就会出现「这个页面记得、那个页面不记得」）。
//
// 约定与仓库既有偏好一致（见 lib/sort-preference.ts）：首次挂载后在 effect 里水合，
// 水合完成才允许写回，避免把默认值覆盖用户存下来的值，也避免 SSR / 静态导出时的水合不一致。
const VIEW_STATE_PREFIX = "artex_view_state:";

function storageKeyOf(key: string) {
  return `${VIEW_STATE_PREFIX}${key}`;
}

function readStoredValue(key: string): unknown {
  const raw = getLocalStorageValue(storageKeyOf(key));
  if (raw === null) return undefined;
  try {
    return JSON.parse(raw);
  } catch {
    return undefined;
  }
}

function writeStoredValue(key: string, value: unknown) {
  setLocalStorageValue(storageKeyOf(key), JSON.stringify(value));
}

/** 整数校验：翻页游标（0 基）、页码、每页条数都走它，畸形值/越界值退回 fallback。 */
export function asCount(
  value: unknown,
  fallback: number,
  options?: { min?: number; allowed?: readonly number[] },
): number {
  const min = options?.min ?? 1;
  if (typeof value !== "number" || !Number.isInteger(value) || value < min) return fallback;
  if (options?.allowed && !options.allowed.includes(value)) return fallback;
  return value;
}

function useStoredValue<T>(
  key: string,
  initial: T,
  parse: (raw: unknown) => T | null,
): [T, React.Dispatch<React.SetStateAction<T>>, boolean] {
  const [value, setValue] = React.useState<T>(initial);
  const [hydrated, setHydrated] = React.useState(false);
  const parseRef = React.useRef(parse);
  parseRef.current = parse;

  // key 为空表示「这次不记」：调用方所在位置的实例可能不该跨挂载保留（例如同一组件被
  // 多处复用却没有稳定的身份），此时退化成普通 state。
  React.useEffect(() => {
    if (!key) {
      setHydrated(true);
      return;
    }
    const raw = readStoredValue(key);
    if (raw !== undefined) {
      const restored = parseRef.current(raw);
      if (restored !== null) setValue(restored);
    }
    setHydrated(true);
  }, [key]);

  React.useEffect(() => {
    if (!hydrated || !key) return;
    writeStoredValue(key, value);
  }, [hydrated, key, value]);

  return [value, setValue, hydrated];
}

/** 数值型视图状态：页码、每页条数、索引。 */
export function usePersistedNumber(
  key: string,
  initial: number,
  options?: { min?: number; allowed?: readonly number[] },
): [number, React.Dispatch<React.SetStateAction<number>>, boolean] {
  return useStoredValue(key, initial, (raw) => asCount(raw, initial, options));
}

/** 字符串型视图状态：搜索词、标签页、下拉筛选。`allowed` 内的枚举值才算数。 */
export function usePersistedString(
  key: string,
  initial: string,
  allowed?: readonly string[],
): [string, React.Dispatch<React.SetStateAction<string>>, boolean] {
  return useStoredValue(key, initial, (raw) => {
    if (typeof raw !== "string") return null;
    if (allowed && !allowed.includes(raw)) return null;
    return raw;
  });
}

/** 布尔型视图状态：如 LLM 录制详情的「原文视图」开关。 */
export function usePersistedBoolean(
  key: string,
  initial: boolean,
): [boolean, React.Dispatch<React.SetStateAction<boolean>>, boolean] {
  return useStoredValue(key, initial, (raw) => (typeof raw === "boolean" ? raw : null));
}

/** 对象型视图状态（如一组筛选项）：校验函数返回 null 表示退回默认值。 */
export function usePersistedJson<T>(
  key: string,
  initial: T,
  parse: (raw: unknown) => T | null,
): [T, React.Dispatch<React.SetStateAction<T>>, boolean] {
  return useStoredValue(key, initial, parse);
}

/** 数组型视图状态：展开分组、已选行、展开的会话 id。 */
export function usePersistedArray<T>(
  key: string,
  initial: T[],
  isItem: (item: unknown) => item is T,
): [T[], React.Dispatch<React.SetStateAction<T[]>>, boolean] {
  const predicateRef = React.useRef(isItem);
  predicateRef.current = isItem;
  return useStoredValue(key, initial, (raw) => {
    if (!Array.isArray(raw)) return null;
    return raw.filter((item) => predicateRef.current(item));
  });
}

export function isString(item: unknown): item is string {
  return typeof item === "string";
}

export function isNumber(item: unknown): item is number {
  return typeof item === "number" && Number.isFinite(item);
}

/** 多个字段的水合状态合并成一个，「还没水合完就别拉数据 / 别重置」用。 */
export function useAllHydrated(...flags: boolean[]): boolean {
  return flags.every(Boolean);
}

/**
 * 只在指纹真的变化时执行重置（跳过挂载那一帧）。
 *
 * 页面里「筛选变了就回第一页 / 清空展开」的 effect 如果照旧在挂载时跑一遍，会把刚从
 * localStorage 水合回来的页码与展开状态立刻清掉 —— 正是这次要修的病根。`enabled`
 * 传入水合状态，首帧只记录基线不重置。
 */
export function useResetOnChange(fingerprint: string, reset: () => void, enabled = true): void {
  const resetRef = React.useRef(reset);
  resetRef.current = reset;
  const baselineRef = React.useRef<string | null>(null);

  React.useEffect(() => {
    if (!enabled) return;
    if (baselineRef.current === null || baselineRef.current === fingerprint) {
      baselineRef.current = fingerprint;
      return;
    }
    baselineRef.current = fingerprint;
    resetRef.current();
  }, [enabled, fingerprint]);
}

/**
 * 恢复出来的页码可能超出结果集（记录被删、数据变少、换了筛选口径），停在空白页很难懂。
 * 数据就绪后把页码收敛到最后一页；`ready` 为 false（还在加载）时不动手。
 */
export function useClampPage(options: {
  page: number;
  pageSize: number;
  total: number;
  ready: boolean;
  setPage: (page: number) => void;
  zeroBased?: boolean;
}): void {
  const { page, pageSize, total, ready, setPage, zeroBased = false } = options;
  React.useEffect(() => {
    if (!ready || total <= 0 || pageSize <= 0) return;
    const lastPage = zeroBased
      ? Math.max(0, Math.ceil(total / pageSize) - 1)
      : Math.max(1, Math.ceil(total / pageSize));
    if (page > lastPage) setPage(lastPage);
  }, [page, pageSize, ready, setPage, total, zeroBased]);
}
