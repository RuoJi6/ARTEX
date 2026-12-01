"use client";

import * as React from "react";

import Link from "next/link";

import { ArrowLeftIcon, LayoutGridIcon, MoreHorizontalIcon } from "lucide-react";
import { useTranslation } from "react-i18next";

import { StatusBadge } from "@/components/status-badge";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent, DrawerHeader, DrawerTitle } from "@/components/ui/drawer";
import { TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { Task } from "@/lib/types";
import { cn } from "@/lib/utils";

export interface TaskDetailMobileHeaderProps {
  task: Task;
  terminal: boolean;
  engineMode: string;
  activeTab: string;
  onSelectTab: (value: string) => void;
  tabs: readonly { value: string; label: string }[];
  interceptPendingCount: number;
  controlButton: React.ReactNode;
  llmControlSlot: React.ReactNode;
  workerControlSlot: React.ReactNode;
  archiveControlSlot: React.ReactNode;
  pauseBannerSlot?: React.ReactNode;
}

export function TaskDetailMobileHeader(props: TaskDetailMobileHeaderProps) {
  const { t } = useTranslation();
  const [infoOpen, setInfoOpen] = React.useState(false);
  const [tabPickerOpen, setTabPickerOpen] = React.useState(false);

  const {
    task,
    terminal,
    engineMode,
    activeTab,
    onSelectTab,
    tabs,
    interceptPendingCount,
    controlButton,
    llmControlSlot,
    workerControlSlot,
    archiveControlSlot,
    pauseBannerSlot,
  } = props;

  return (
    <>
      <header className="mobile-safe-top sticky top-0 z-30 border-b bg-background/95 backdrop-blur-md md:hidden">
        <div className="flex flex-col gap-3 px-4 pt-3.5 pb-3">
          {/* 第 1 行：清爽单行（返回 + 任务名 + 轻巧操作 + 更多） */}
          <div className="flex min-w-0 items-center gap-2">
            <Button asChild variant="ghost" size="icon" className="-ml-1.5 size-8 shrink-0 rounded-full">
              <Link href="/function/tasks" prefetch={false} aria-label={t("mobile.back")}>
                <ArrowLeftIcon className="size-4" aria-hidden="true" />
              </Link>
            </Button>

            <button
              type="button"
              onClick={() => setInfoOpen(true)}
              className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
            >
              <span className="min-w-0 flex-1 truncate font-semibold text-sm leading-snug">
                {task.name ? task.name : task.description}
              </span>
              <StatusBadge
                stopReason={task.stop_reason}
                domain={terminal ? "task" : "engine"}
                value={terminal ? task.status : engineMode}
                dot
                className="shrink-0 px-1.5 py-0 text-[10px]"
              />
            </button>

            <div className="flex shrink-0 items-center gap-1">
              {controlButton}
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="size-8 rounded-full"
                onClick={() => setInfoOpen(true)}
                aria-label={t("mobile.tasks.moreInfo")}
              >
                <MoreHorizontalIcon className="size-4" aria-hidden="true" />
              </Button>
            </div>
          </div>

          {/* 暂停原因告警（仅存在时显示） */}
          {pauseBannerSlot}

          {/* 第 2 行：横向滑动胶囊 Tabs + 全部标签网格跳转 */}
          <div className="flex min-w-0 items-center gap-2">
            <div className="no-scrollbar min-w-0 flex-1 overflow-x-auto">
              <TabsList variant="default" className="h-8 min-w-max p-0.5">
                {tabs.map((item) => (
                  <TabsTrigger key={item.value} value={item.value} className="h-7 px-2.5 text-xs">
                    {item.label}
                    {item.value === "intercept" && interceptPendingCount > 0 && (
                      <span className="ml-1 inline-flex h-4 min-w-[16px] items-center justify-center rounded-full bg-amber-500 px-1 font-semibold text-[10px] text-white leading-none">
                        {interceptPendingCount > 99 ? "99+" : interceptPendingCount}
                      </span>
                    )}
                  </TabsTrigger>
                ))}
              </TabsList>
            </div>
            <Button
              type="button"
              variant="outline"
              size="icon"
              className="size-8 shrink-0 rounded-lg"
              onClick={() => setTabPickerOpen(true)}
              aria-label={t("mobile.tasks.allTabs")}
            >
              <LayoutGridIcon className="size-3.5" aria-hidden="true" />
            </Button>
          </div>
        </div>
      </header>

      {/* 任务信息与控制抽屉 */}
      <Drawer open={infoOpen} onOpenChange={setInfoOpen}>
        <DrawerContent className="mobile-safe-bottom max-h-[82dvh]">
          <DrawerHeader className="border-b pb-3 text-left">
            <DrawerTitle className="text-sm">{t("mobile.tasks.moreInfo")}</DrawerTitle>
          </DrawerHeader>
          <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4">
            <div className="space-y-1.5 rounded-xl border bg-muted/20 p-3">
              <div className="font-semibold text-sm">{task.name ? task.name : task.description}</div>
              <div className="font-mono text-muted-foreground text-xs">ID: {task.id}</div>
              {task.goal && <p className="pt-1 text-muted-foreground text-xs leading-relaxed">{task.goal}</p>}
              {task.remark && <p className="text-muted-foreground text-xs">{task.remark}</p>}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              {llmControlSlot}
              {archiveControlSlot}
            </div>

            <div className="rounded-xl border bg-card p-3">{workerControlSlot}</div>
          </div>
        </DrawerContent>
      </Drawer>

      {/* 13 个标签快捷网格切换抽屉 */}
      <Drawer open={tabPickerOpen} onOpenChange={setTabPickerOpen}>
        <DrawerContent className="mobile-safe-bottom max-h-[75dvh]">
          <DrawerHeader className="border-b pb-3 text-left">
            <DrawerTitle className="text-sm">{t("mobile.tasks.allTabs")}</DrawerTitle>
          </DrawerHeader>
          <div className="grid grid-cols-3 gap-2 overflow-y-auto px-4 py-4">
            {tabs.map((item) => {
              const active = activeTab === item.value;
              return (
                <button
                  key={item.value}
                  type="button"
                  onClick={() => {
                    onSelectTab(item.value);
                    setTabPickerOpen(false);
                  }}
                  className={cn(
                    "relative flex items-center justify-center rounded-xl border px-2 py-3 text-center font-medium text-xs transition-colors active:scale-[0.98]",
                    active
                      ? "border-primary/40 bg-primary/10 text-primary"
                      : "bg-muted/30 text-foreground hover:bg-accent/50",
                  )}
                >
                  <span className="truncate">{item.label}</span>
                  {item.value === "intercept" && interceptPendingCount > 0 && (
                    <span className="ml-1 inline-flex h-4 min-w-[16px] items-center justify-center rounded-full bg-amber-500 px-1 font-semibold text-[10px] text-white leading-none">
                      {interceptPendingCount > 99 ? "99+" : interceptPendingCount}
                    </span>
                  )}
                </button>
              );
            })}
          </div>
        </DrawerContent>
      </Drawer>
    </>
  );
}
