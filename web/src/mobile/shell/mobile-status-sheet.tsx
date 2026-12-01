"use client";

import * as React from "react";

import Link from "next/link";

import { Globe2Icon, KeyRound, Languages, Loader2Icon, LogOut, Monitor, Moon, RefreshCwIcon, Sun } from "lucide-react";
import { useTranslation } from "react-i18next";

import { useEgressIp } from "@/app/(main)/_components/egress-ip-banner";
import { LiveClock } from "@/app/(main)/_components/live-clock";
import { ChangePasswordDialog } from "@/app/(main)/_components/sidebar/change-password-dialog";
import { UpdateBadge } from "@/app/(main)/_components/update-badge";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent, DrawerDescription, DrawerHeader, DrawerTitle } from "@/components/ui/drawer";
import { type AppLocale, LOCALE_STORAGE_KEY, resolveLocale } from "@/i18n/config";
import { auth } from "@/lib/auth";
import { persistPreference } from "@/lib/preferences/preferences-storage";
import type { EgressCheck } from "@/lib/types";
import { cn, getInitials } from "@/lib/utils";
import { usePreferencesStore } from "@/stores/preferences/preferences-provider";

const THEME_OPTIONS = [
  { value: "light", icon: Sun },
  { value: "dark", icon: Moon },
  { value: "system", icon: Monitor },
] as const;

export function MobileStatusSheet({
  open,
  onOpenChange,
  version,
  user,
}: {
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly version: string;
  readonly user: {
    readonly id: string;
    readonly name: string;
    readonly email: string;
    readonly avatar: string;
    readonly role: string;
  };
}) {
  const { t, i18n } = useTranslation();
  const locale = resolveLocale(i18n.resolvedLanguage);
  const themeMode = usePreferencesStore((s) => s.themeMode);
  const setThemeMode = usePreferencesStore((s) => s.setThemeMode);
  const {
    enabled: egressEnabled,
    isLoading: egressLoading,
    report: egressReport,
    error: egressError,
    probeEgress,
  } = useEgressIp();
  const [pwOpen, setPwOpen] = React.useState(false);

  const selectTheme = (nextTheme: "light" | "dark" | "system") => {
    setThemeMode(nextTheme);
    void persistPreference("theme_mode", nextTheme);
  };

  const selectLanguage = (next: AppLocale) => {
    void i18n.changeLanguage(next);
    try {
      localStorage.setItem(LOCALE_STORAGE_KEY, next);
    } catch {
      // 忽略禁用持久化存储时的异常
    }
  };

  const handleLogout = () => {
    auth.clearToken();
    window.location.href = "/login";
  };

  const formatEgressCheck = (check: EgressCheck | undefined) => {
    if (!check) return t("settings.noProbeResult");
    if (check.skipped) return t("settings.notConfigured");
    if (check.result.ok) return check.result.exit_ip || t("settings.connected");
    return t("settings.probeFailed");
  };

  const directCheck = egressReport?.checks.find((c) => c.key === "direct");
  const globalCheck = egressReport?.checks.find((c) => c.key === "global");

  return (
    <>
      <Drawer open={open} onOpenChange={onOpenChange}>
        <DrawerContent className="mobile-safe-bottom max-h-[85dvh]">
          <DrawerHeader className="border-b pb-3 text-left">
            <DrawerTitle>{t("mobile.statusSheetTitle")}</DrawerTitle>
            <DrawerDescription>{t("mobile.statusSheetDesc")}</DrawerDescription>
          </DrawerHeader>

          <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4">
            {/* 账号卡片 */}
            <div className="flex items-center gap-3 rounded-xl border bg-card p-3">
              <Avatar className="size-10 rounded-lg">
                <AvatarImage src={user.avatar || undefined} alt={user.name} />
                <AvatarFallback>{getInitials(user.name)}</AvatarFallback>
              </Avatar>
              <div className="min-w-0 flex-1">
                <p className="truncate font-semibold text-sm">{user.name}</p>
                <p className="truncate text-muted-foreground text-xs capitalize">{user.role}</p>
              </div>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => {
                  onOpenChange(false);
                  setPwOpen(true);
                }}
              >
                <KeyRound className="size-3.5" aria-hidden="true" />
                {t("account.changePassword")}
              </Button>
            </div>

            {/* 外观主题 */}
            <div className="space-y-2 rounded-xl border bg-card p-3">
              <div className="font-medium text-muted-foreground text-xs">{t("mobile.theme")}</div>
              <div className="grid grid-cols-3 gap-1.5">
                {THEME_OPTIONS.map(({ value, icon: Icon }) => {
                  const active = themeMode === value;
                  return (
                    <Button
                      key={value}
                      type="button"
                      size="sm"
                      variant={active ? "default" : "outline"}
                      className="h-9 gap-1.5 text-xs"
                      onClick={() => selectTheme(value)}
                    >
                      <Icon className="size-3.5" aria-hidden="true" />
                      {t(`theme.${value}`)}
                    </Button>
                  );
                })}
              </div>
            </div>

            {/* 界面语言 */}
            <div className="space-y-2 rounded-xl border bg-card p-3">
              <div className="flex items-center gap-1.5 font-medium text-muted-foreground text-xs">
                <Languages className="size-3.5" aria-hidden="true" />
                {t("mobile.language")}
              </div>
              <div className="grid grid-cols-2 gap-1.5">
                {(
                  [
                    { value: "zh-CN", label: "简体中文" },
                    { value: "en", label: "English" },
                  ] as const
                ).map((item) => (
                  <Button
                    key={item.value}
                    type="button"
                    size="sm"
                    variant={locale === item.value ? "default" : "outline"}
                    className="h-9 text-xs"
                    onClick={() => selectLanguage(item.value)}
                  >
                    {item.label}
                  </Button>
                ))}
              </div>
            </div>

            {/* 出口网络状态 */}
            <div className="space-y-2 rounded-xl border bg-card p-3">
              <div className="flex items-center justify-between gap-2">
                <span className="flex items-center gap-1.5 font-medium text-muted-foreground text-xs">
                  <Globe2Icon className="size-3.5" aria-hidden="true" />
                  {t("mobile.egressStatus")}
                </span>
                {egressEnabled && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    disabled={egressLoading}
                    onClick={() => void probeEgress()}
                    aria-label={t("settings.refreshEgress")}
                  >
                    <RefreshCwIcon className={cn("size-3.5", egressLoading && "animate-spin")} aria-hidden="true" />
                  </Button>
                )}
              </div>
              {!egressEnabled ? (
                <div className="flex items-center justify-between gap-2 text-muted-foreground text-xs">
                  <span>{t("mobile.egressDisabled")}</span>
                  <Link
                    href="/system/settings"
                    prefetch={false}
                    onClick={() => onOpenChange(false)}
                    className="font-medium text-primary underline-offset-4 hover:underline"
                  >
                    {t("nav.settings")}
                  </Link>
                </div>
              ) : egressLoading ? (
                <div className="flex items-center gap-1.5 text-muted-foreground text-xs">
                  <Loader2Icon className="size-3.5 animate-spin" aria-hidden="true" />
                  {t("settings.probingIp")}
                </div>
              ) : egressError ? (
                <p className="text-destructive text-xs">
                  {t("settings.probeFailedPrefix")}
                  {t(egressError, { defaultValue: egressError })}
                </p>
              ) : (
                <div className="space-y-1 text-xs">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">{t("settings.directIp")}</span>
                    <span className="font-mono">{formatEgressCheck(directCheck)}</span>
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-muted-foreground">{t("settings.globalProxyIp")}</span>
                    <span className="font-mono">{formatEgressCheck(globalCheck)}</span>
                  </div>
                </div>
              )}
            </div>

            {/* 系统信息 */}
            <div className="space-y-2 rounded-xl border bg-card p-3">
              <div className="font-medium text-muted-foreground text-xs">{t("mobile.systemInfo")}</div>
              <div className="flex flex-wrap items-center justify-between gap-2">
                {version && (
                  <span className="font-mono text-muted-foreground text-xs tabular-nums">
                    {t("common.version")} · {version}
                  </span>
                )}
                <LiveClock className="inline-flex!" />
              </div>
              <div>
                <UpdateBadge />
              </div>
            </div>

            {/* 退出登录 */}
            <Button type="button" variant="destructive" className="w-full" onClick={handleLogout}>
              <LogOut className="size-4" aria-hidden="true" />
              {t("account.logout")}
            </Button>
          </div>
        </DrawerContent>
      </Drawer>
      <ChangePasswordDialog open={pwOpen} onOpenChange={setPwOpen} />
    </>
  );
}
