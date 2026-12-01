"use client";

import Link from "next/link";

import { Activity, ClipboardList, Network, Settings2 } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Drawer, DrawerContent, DrawerDescription, DrawerHeader, DrawerTitle } from "@/components/ui/drawer";
import { cn } from "@/lib/utils";
import { getSidebarItems } from "@/navigation/sidebar/sidebar-items";

import { normalizePathname } from "./route-meta";

const QUICK_ACCESS_ITEMS = [
  { id: "approvals", url: "/system/intercept/approvals", icon: ClipboardList },
  { id: "assets", url: "/function/assets", icon: Network },
  { id: "traffic", url: "/function/traffic", icon: Activity },
  { id: "settings", url: "/system/settings", icon: Settings2 },
] as const;

export function MobileMoreSheet({
  open,
  onOpenChange,
  currentPath,
}: {
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly currentPath: string;
}) {
  const { t } = useTranslation();
  const normalizedCurrent = normalizePathname(currentPath);
  const groups = getSidebarItems(t);

  return (
    <Drawer open={open} onOpenChange={onOpenChange}>
      <DrawerContent className="mobile-safe-bottom max-h-[86dvh]">
        <DrawerHeader className="border-b pb-3 text-left">
          <DrawerTitle>{t("mobile.menu")}</DrawerTitle>
          <DrawerDescription>{t("mobile.menuDesc")}</DrawerDescription>
        </DrawerHeader>

        <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4">
          <section className="space-y-2.5">
            <h3 className="px-0.5 font-medium text-muted-foreground text-xs">{t("mobile.quickActions")}</h3>
            <div className="grid grid-cols-4 gap-2">
              {QUICK_ACCESS_ITEMS.map((item) => {
                const Icon = item.icon;
                const active = normalizedCurrent === item.url;
                return (
                  <Link
                    key={item.id}
                    href={item.url}
                    prefetch={false}
                    onClick={() => onOpenChange(false)}
                    className={cn(
                      "flex flex-col items-center justify-center gap-1.5 rounded-xl border px-2 py-2.5 text-center transition-colors active:scale-[0.98]",
                      active
                        ? "border-primary/40 bg-primary/10 text-primary"
                        : "bg-card text-foreground hover:bg-accent/60",
                    )}
                  >
                    <Icon className="size-4.5 shrink-0" aria-hidden="true" />
                    <span className="line-clamp-1 font-medium text-[11px]">{t(`nav.${item.id}`)}</span>
                  </Link>
                );
              })}
            </div>
          </section>

          {groups.map((group) => (
            <section key={group.id} className="space-y-2.5">
              <h3 className="px-0.5 font-medium text-muted-foreground text-xs">{group.label}</h3>
              <div className="grid grid-cols-3 gap-2">
                {group.items.map((item) => {
                  if (item.subItems) return null;
                  const Icon = item.icon;
                  const itemPath = normalizePathname(item.url);
                  const active = normalizedCurrent === itemPath;
                  return (
                    <Link
                      key={item.id}
                      href={item.url}
                      prefetch={false}
                      onClick={() => onOpenChange(false)}
                      className={cn(
                        "flex flex-col items-center justify-center gap-1.5 rounded-xl border px-2 py-3 text-center transition-colors active:scale-[0.98]",
                        active
                          ? "border-primary/40 bg-primary/10 text-primary"
                          : "bg-muted/30 text-foreground hover:bg-accent/60",
                      )}
                    >
                      {Icon && <Icon className="size-5 shrink-0" aria-hidden="true" />}
                      <span className="line-clamp-1 font-medium text-xs">{item.title}</span>
                    </Link>
                  );
                })}
              </div>
            </section>
          ))}
        </div>
      </DrawerContent>
    </Drawer>
  );
}
