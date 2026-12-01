"use client";

import type { ReactNode } from "react";

import { usePathname } from "next/navigation";

import { useTranslation } from "react-i18next";

import { cn } from "@/lib/utils";

import { MobileBottomNav } from "./mobile-bottom-nav";
import { MobileTopBar } from "./mobile-top-bar";
import { resolveMobileRouteMeta } from "./route-meta";

export function MobileShellChrome({
  version,
  user,
  children,
}: {
  readonly version: string;
  readonly user: {
    readonly id: string;
    readonly name: string;
    readonly email: string;
    readonly avatar: string;
    readonly role: string;
  };
  readonly children: ReactNode;
}) {
  const { t } = useTranslation();
  const pathname = usePathname();
  const meta = resolveMobileRouteMeta(pathname, t);

  return (
    <>
      {!meta.hideTopBar && <MobileTopBar meta={meta} version={version} user={user} className="md:hidden" />}
      <div
        data-mobile-content="true"
        className={cn(
          "min-h-0 min-w-0 flex-1 overflow-x-hidden p-3 has-data-[content-padding=false]:p-0 md:p-6 md:has-data-[content-padding=false]:p-0",
          !meta.hideBottomNav &&
            "pb-[calc(var(--mobile-bottomnav-height)+env(safe-area-inset-bottom,0px)+0.75rem)] has-data-[content-padding=false]:pb-[calc(var(--mobile-bottomnav-height)+env(safe-area-inset-bottom,0px))] md:pb-6 md:has-data-[content-padding=false]:pb-0",
        )}
      >
        {children}
      </div>
      <MobileBottomNav meta={meta} className="md:hidden" />
    </>
  );
}
