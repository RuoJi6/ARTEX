"use client";

import { enUS } from "date-fns/locale/en-US";
import { zhCN } from "date-fns/locale/zh-CN";

import { useLiveTranslation } from "./use-live-translation";

export function useDateLocale() {
  const { locale } = useLiveTranslation();
  return {
    locale,
    dateLocale: locale === "en" ? enUS : zhCN,
    datePattern: locale === "en" ? "MMM d, yyyy" : "yyyy年M月d日",
  };
}
