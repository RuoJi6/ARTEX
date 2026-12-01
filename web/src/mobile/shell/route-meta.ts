import type { TFunction } from "i18next";

import { getSidebarItems } from "@/navigation/sidebar/sidebar-items";

export const MOBILE_PRIMARY_TAB_URLS = ["/dashboard", "/chat", "/function/tasks", "/function/findings"] as const;

export function normalizePathname(pathname: string): string {
  const decoded = (() => {
    try {
      return decodeURIComponent(pathname);
    } catch {
      return pathname;
    }
  })();
  const stripped = decoded.replace(/\/+$/, "");
  return stripped === "" ? "/" : stripped;
}

export interface MobileRouteMeta {
  normalizedPath: string;
  title: string;
  isDetail: boolean;
  backHref?: string;
  hideTopBar: boolean;
  hideBottomNav: boolean;
  isPrimaryTab: boolean;
}

export function resolveMobileRouteMeta(pathname: string, t: TFunction): MobileRouteMeta {
  const normalizedPath = normalizePathname(pathname);

  if (normalizedPath === "/chat") {
    return {
      normalizedPath,
      title: t("nav.chat"),
      isDetail: false,
      hideTopBar: true,
      hideBottomNav: false,
      isPrimaryTab: true,
    };
  }

  if (normalizedPath.startsWith("/function/tasks/")) {
    return {
      normalizedPath,
      title: t("mobile.detail.task"),
      isDetail: true,
      backHref: "/function/tasks",
      hideTopBar: false,
      hideBottomNav: true,
      isPrimaryTab: false,
    };
  }

  if (normalizedPath === "/function/findings/detail") {
    return {
      normalizedPath,
      title: t("mobile.detail.finding"),
      isDetail: true,
      backHref: "/function/findings",
      hideTopBar: false,
      hideBottomNav: true,
      isPrimaryTab: false,
    };
  }

  if (normalizedPath === "/function/findings/case") {
    return {
      normalizedPath,
      title: t("mobile.detail.findingCase"),
      isDetail: true,
      backHref: "/function/findings",
      hideTopBar: false,
      hideBottomNav: true,
      isPrimaryTab: false,
    };
  }

  if (normalizedPath.startsWith("/system/agents/")) {
    return {
      normalizedPath,
      title: t("mobile.detail.agent"),
      isDetail: true,
      backHref: "/system/agents",
      hideTopBar: false,
      hideBottomNav: true,
      isPrimaryTab: false,
    };
  }

  const allItems = getSidebarItems(t).flatMap((group) =>
    group.items.flatMap((item) => (item.subItems ? item.subItems : [item])),
  );
  const matched = allItems.find((item) => normalizePathname(item.url) === normalizedPath);
  const isPrimaryTab = (MOBILE_PRIMARY_TAB_URLS as readonly string[]).includes(normalizedPath);

  return {
    normalizedPath,
    title: matched?.title ?? "ARTEX",
    isDetail: false,
    hideTopBar: false,
    hideBottomNav: false,
    isPrimaryTab,
  };
}
