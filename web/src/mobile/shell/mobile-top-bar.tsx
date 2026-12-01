"use client";

import * as React from "react";

import { useRouter } from "next/navigation";

import { ArrowLeftIcon, SlidersHorizontalIcon } from "lucide-react";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

import { MobileSearchButton } from "./mobile-search-sheet";
import { MobileStatusSheet } from "./mobile-status-sheet";
import type { MobileRouteMeta } from "./route-meta";

export function MobileTopBar({
  meta,
  version,
  user,
  className,
}: {
  readonly meta: MobileRouteMeta;
  readonly version: string;
  readonly user: {
    readonly id: string;
    readonly name: string;
    readonly email: string;
    readonly avatar: string;
    readonly role: string;
  };
  readonly className?: string;
}) {
  const { t } = useTranslation();
  const router = useRouter();
  const [statusOpen, setStatusOpen] = React.useState(false);

  const handleBack = () => {
    if (window.history.length > 1) {
      router.back();
    } else if (meta.backHref) {
      router.push(meta.backHref);
    } else {
      router.push("/dashboard");
    }
  };

  return (
    <>
      <header
        className={cn(
          "mobile-safe-top sticky top-0 z-40 shrink-0 border-b bg-background/85 backdrop-blur-md",
          className,
        )}
      >
        <div className="flex h-12 min-w-0 items-center gap-2 px-3">
          {meta.isDetail ? (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="-ml-1 size-9 shrink-0 rounded-full"
              onClick={handleBack}
              aria-label={t("mobile.back")}
            >
              <ArrowLeftIcon className="size-4.5" aria-hidden="true" />
            </Button>
          ) : (
            <div className="flex size-7 shrink-0 items-center justify-center rounded-lg bg-muted/60">
              {/* eslint-disable-next-line @next/next/no-img-element */}
              <img src="/logo.png" alt="ARTEX" width={20} height={20} className="size-5 object-contain" />
            </div>
          )}

          <h1 className="min-w-0 flex-1 truncate font-semibold text-[15px] tracking-tight">{meta.title}</h1>

          <div className="flex shrink-0 items-center gap-0.5">
            <MobileSearchButton />
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-9 rounded-full"
              onClick={() => setStatusOpen(true)}
              aria-label={t("mobile.statusSheetTitle")}
            >
              <SlidersHorizontalIcon className="size-[18px]" aria-hidden="true" />
            </Button>
          </div>
        </div>
      </header>

      <MobileStatusSheet open={statusOpen} onOpenChange={setStatusOpen} version={version} user={user} />
    </>
  );
}
