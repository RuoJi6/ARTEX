"use client";

import * as React from "react";

import Link from "next/link";

import { Bug, LayoutDashboard, LayoutGrid, MessageSquare, Target } from "lucide-react";
import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

import { MobileMoreSheet } from "./mobile-more-sheet";
import type { MobileRouteMeta } from "./route-meta";

const PRIMARY_TABS = [
  { id: "overview", url: "/dashboard", icon: LayoutDashboard, labelKey: "mobile.tab.overview" },
  { id: "chat", url: "/chat", icon: MessageSquare, labelKey: "mobile.tab.chat" },
  { id: "tasks", url: "/function/tasks", icon: Target, labelKey: "mobile.tab.tasks" },
  { id: "findings", url: "/function/findings", icon: Bug, labelKey: "mobile.tab.findings" },
] as const;

export function MobileBottomNav({ meta, className }: { readonly meta: MobileRouteMeta; readonly className?: string }) {
  const { t } = useTranslation();
  const [moreOpen, setMoreOpen] = React.useState(false);

  if (meta.hideBottomNav) {
    return null;
  }

  const moreActive = !meta.isPrimaryTab && !meta.isDetail;

  return (
    <>
      <nav
        aria-label={t("mobile.menu")}
        className={cn(
          "mobile-safe-bottom fixed inset-x-0 bottom-0 z-40 border-t bg-background shadow-[0_-1px_8px_rgba(0,0,0,0.04)]",
          className,
        )}
      >
        <div className="grid h-15 grid-cols-5 items-center px-1">
          {PRIMARY_TABS.map((tab) => {
            const Icon = tab.icon;
            const active = meta.normalizedPath === tab.url;
            return (
              <Link
                key={tab.id}
                href={tab.url}
                prefetch={false}
                aria-current={active ? "page" : undefined}
                className={cn(
                  "flex h-full flex-col items-center justify-center gap-0.5 rounded-lg transition-colors active:scale-95",
                  active ? "text-primary" : "text-muted-foreground hover:text-foreground",
                )}
              >
                <span
                  className={cn(
                    "flex h-7 w-11 items-center justify-center rounded-full transition-colors",
                    active && "bg-primary/12",
                  )}
                >
                  <Icon className="size-[19px]" strokeWidth={active ? 2.2 : 1.8} aria-hidden="true" />
                </span>
                <span className={cn("text-[10px] leading-none", active ? "font-semibold" : "font-medium")}>
                  {t(tab.labelKey)}
                </span>
              </Link>
            );
          })}

          <button
            type="button"
            onClick={() => setMoreOpen(true)}
            aria-expanded={moreOpen}
            className={cn(
              "flex h-full flex-col items-center justify-center gap-0.5 rounded-lg transition-colors active:scale-95",
              moreActive || moreOpen ? "text-primary" : "text-muted-foreground hover:text-foreground",
            )}
          >
            <span
              className={cn(
                "flex h-7 w-11 items-center justify-center rounded-full transition-colors",
                (moreActive || moreOpen) && "bg-primary/12",
              )}
            >
              <LayoutGrid className="size-[19px]" strokeWidth={moreActive || moreOpen ? 2.2 : 1.8} aria-hidden="true" />
            </span>
            <span className={cn("text-[10px] leading-none", moreActive || moreOpen ? "font-semibold" : "font-medium")}>
              {t("mobile.tab.more")}
            </span>
          </button>
        </div>
      </nav>

      <MobileMoreSheet open={moreOpen} onOpenChange={setMoreOpen} currentPath={meta.normalizedPath} />
    </>
  );
}
