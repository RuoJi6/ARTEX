"use client";

import type * as React from "react";

import { useRouter } from "next/navigation";

import { ArrowLeftIcon, PanelLeftIcon, PlusIcon } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent, DrawerHeader, DrawerTitle } from "@/components/ui/drawer";

export function ChatMobileChrome({
  title,
  subtitle,
  hasRunning,
  drawerOpen,
  onDrawerOpenChange,
  onNewChat,
  conversationList,
  children,
}: {
  readonly title: string;
  readonly subtitle?: string;
  readonly hasRunning?: boolean;
  readonly drawerOpen: boolean;
  readonly onDrawerOpenChange: (open: boolean) => void;
  readonly onNewChat: () => void;
  readonly conversationList: React.ReactNode;
  readonly children: React.ReactNode;
}) {
  const { t } = useTranslation();
  const router = useRouter();

  const handleBack = () => {
    if (window.history.length > 1) {
      router.back();
    } else {
      router.push("/dashboard");
    }
  };

  return (
    <div
      data-content-padding="false"
      className="flex h-[calc(100dvh-var(--mobile-bottomnav-height)-env(safe-area-inset-bottom,0px))] min-w-0 flex-col overflow-hidden bg-background"
    >
      {/* 移动端专属全屏聊天顶部栏 */}
      <header className="mobile-safe-top shrink-0 border-b bg-background/90 backdrop-blur-md">
        <div className="flex h-12 min-w-0 items-center gap-1 px-2">
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-9 shrink-0 rounded-full"
            onClick={handleBack}
            aria-label={t("mobile.back")}
          >
            <ArrowLeftIcon className="size-4.5" aria-hidden="true" />
          </Button>

          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="relative size-9 shrink-0 rounded-full"
            onClick={() => onDrawerOpenChange(true)}
            aria-label={t("mobile.chat.conversations")}
          >
            <PanelLeftIcon className="size-[18px]" aria-hidden="true" />
            {hasRunning && (
              <span className="absolute top-2 right-2 size-2 rounded-full bg-primary" aria-hidden="true" />
            )}
          </Button>

          <button
            type="button"
            onClick={() => onDrawerOpenChange(true)}
            className="flex min-w-0 flex-1 flex-col items-start justify-center rounded-lg px-1.5 py-1 text-left active:bg-accent/60"
          >
            <span className="w-full truncate font-semibold text-sm leading-tight">{title}</span>
            {subtitle && (
              <span className="w-full truncate text-[11px] text-muted-foreground leading-tight">{subtitle}</span>
            )}
          </button>

          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="size-9 shrink-0 rounded-full"
            onClick={onNewChat}
            aria-label={t("overview.createConversation")}
          >
            <PlusIcon className="size-[19px]" aria-hidden="true" />
          </Button>
        </div>
      </header>

      {/* 全屏对话主视图（直接复用 ChatView / DraftChat） */}
      <div className="flex min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-background">{children}</div>

      {/* 左侧全高会话列表抽屉 */}
      <Drawer direction="left" open={drawerOpen} onOpenChange={onDrawerOpenChange}>
        <DrawerContent className="mobile-safe-top mobile-safe-bottom flex h-dvh w-[84vw] max-w-80 flex-col p-0">
          <DrawerHeader className="border-b px-3.5 py-3 text-left">
            <DrawerTitle className="text-sm">{t("mobile.chat.conversations")}</DrawerTitle>
          </DrawerHeader>
          <div className="flex min-h-0 flex-1 flex-col overflow-hidden">{conversationList}</div>
        </DrawerContent>
      </Drawer>
    </div>
  );
}
