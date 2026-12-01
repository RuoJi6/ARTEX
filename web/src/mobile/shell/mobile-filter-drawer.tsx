"use client";

import type { ReactNode } from "react";

import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import {
  Drawer,
  DrawerContent,
  DrawerDescription,
  DrawerFooter,
  DrawerHeader,
  DrawerTitle,
} from "@/components/ui/drawer";

export function MobileFilterDrawer({
  open,
  onOpenChange,
  title,
  description,
  onReset,
  children,
}: {
  readonly open: boolean;
  readonly onOpenChange: (open: boolean) => void;
  readonly title?: string;
  readonly description?: string;
  readonly onReset?: () => void;
  readonly children: ReactNode;
}) {
  const { t } = useTranslation();

  return (
    <Drawer open={open} onOpenChange={onOpenChange}>
      <DrawerContent className="mobile-safe-bottom max-h-[82dvh]">
        <DrawerHeader className="border-b pb-3 text-left">
          <DrawerTitle>{title ?? t("mobile.filter")}</DrawerTitle>
          {description && <DrawerDescription>{description}</DrawerDescription>}
        </DrawerHeader>
        <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-4 py-4">{children}</div>
        <DrawerFooter className="flex-row gap-2 border-t pt-3">
          {onReset && (
            <Button type="button" variant="outline" className="flex-1" onClick={onReset}>
              {t("mobile.reset")}
            </Button>
          )}
          <Button type="button" className="flex-1" onClick={() => onOpenChange(false)}>
            {t("mobile.apply")}
          </Button>
        </DrawerFooter>
      </DrawerContent>
    </Drawer>
  );
}
