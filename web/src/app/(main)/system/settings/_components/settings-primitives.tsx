"use client";

import type * as React from "react";

import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Label } from "@/components/ui/label";
import { cn } from "@/lib/utils";

export function SettingsSectionCard({
  icon: Icon,
  title,
  badge,
  description,
  action,
  children,
  contentClassName,
}: {
  icon: React.ComponentType<{ className?: string }>;
  title: React.ReactNode;
  badge?: React.ReactNode;
  description?: React.ReactNode;
  action?: React.ReactNode;
  children: React.ReactNode;
  contentClassName?: string;
}) {
  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-1 items-start gap-3">
          <div className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border bg-muted/60 text-foreground">
            <Icon className="size-4" />
          </div>
          <div className="min-w-0 flex-1 space-y-1">
            <CardTitle className="flex flex-wrap items-center gap-2 text-base leading-snug">
              <span>{title}</span>
              {badge}
            </CardTitle>
            {description ? <CardDescription className="leading-relaxed">{description}</CardDescription> : null}
          </div>
        </div>
        {action ? <div className="shrink-0">{action}</div> : null}
      </CardHeader>
      <CardContent className={contentClassName}>{children}</CardContent>
    </Card>
  );
}

export function SettingRow({
  htmlFor,
  title,
  badge,
  description,
  descriptionId,
  control,
  indented = false,
  className,
}: {
  htmlFor?: string;
  title: React.ReactNode;
  badge?: React.ReactNode;
  description?: React.ReactNode;
  descriptionId?: string;
  control: React.ReactNode;
  indented?: boolean;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "flex items-start justify-between gap-4 py-3.5 first:pt-0 last:pb-0",
        indented && "border-border/70 border-l-2 pl-4",
        className,
      )}
    >
      <div className="min-w-0 flex-1 space-y-1">
        <div className="flex flex-wrap items-center gap-2">
          {htmlFor ? (
            <Label htmlFor={htmlFor} className="cursor-pointer font-medium text-sm leading-snug">
              {title}
            </Label>
          ) : (
            <span className="font-medium text-sm leading-snug">{title}</span>
          )}
          {badge}
        </div>
        {description ? (
          <p id={descriptionId} className="text-muted-foreground text-xs leading-relaxed">
            {description}
          </p>
        ) : null}
      </div>
      <div className="shrink-0 pt-0.5">{control}</div>
    </div>
  );
}
