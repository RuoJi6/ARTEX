"use client";

import * as React from "react";

import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { useUITranslation } from "@/i18n/use-ui-translation";
import { formatTtftMs, isLowSampleCount, normalizeRateStats, ttftAvgMs } from "@/lib/tps";
import type { RateStats } from "@/lib/types";
import { cn } from "@/lib/utils";

// LowSampleBadge is the small visible low-confidence hint shown next to the
// speed value whenever 0 < samples < 5. "samples" are qualified speed calls
// (not sessions/conversations). It is display-only and does not change the
// metric or its qualification. `short` renders just "模型有效调用次数少 / Few valid calls".
// The badge is visible in the row (not inside the TTFT-only disclosure), and is
// used only while 0 < samples < 5 (samples = qualified model calls, not sessions).
export function LowSampleBadge({
  samples,
  className,
  short = false,
}: {
  samples: number | null | undefined;
  className?: string;
  short?: boolean;
}) {
  const { ui } = useUITranslation();
  if (!isLowSampleCount(samples)) return null;
  return (
    <span
      className={cn(
        "inline-flex shrink-0 items-center rounded border border-amber-500/40 bg-amber-500/15 px-1.5 py-0.5 text-[10px] leading-none font-medium text-amber-700 dark:text-amber-300",
        className,
      )}
    >
      {short
        ? ui("overview.tpsLowSampleShort")
        : ui("overview.tpsLowSample", { samples: samples as number })}
    </span>
  );
}

// RateTooltip is the minimal speed companion: its only hover/focus/click/tap
// content is one line — average TTFT to first output from `ttft_avg_ms`.
// When the field is absent/null or there are no TTFT samples, children render
// as a plain non-interactive element (no overlay, no tab stop).
export function RateTooltip({
  rate,
  side = "top",
  align = "center",
  triggerClassName,
  children,
}: {
  rate?: Partial<RateStats> | null;
  side?: "top" | "right" | "bottom" | "left";
  align?: "start" | "center" | "end";
  triggerClassName?: string;
  children: React.ReactNode;
}) {
  const { ui } = useUITranslation();
  const avgMs = ttftAvgMs(normalizeRateStats(rate));
  const label = avgMs == null ? "" : ui("overview.tpsTtftAvg", { value: formatTtftMs(avgMs) });
  const [open, setOpen] = React.useState(false);
  const contentId = React.useId();
  const closeTimer = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const pointerDown = React.useRef(false);

  const cancelClose = React.useCallback(() => {
    if (closeTimer.current) {
      clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  }, []);
  const scheduleClose = React.useCallback(() => {
    cancelClose();
    closeTimer.current = setTimeout(() => setOpen(false), 140);
  }, [cancelClose]);
  React.useEffect(() => cancelClose, [cancelClose]);

  const handleOpenChange = React.useCallback(
    (next: boolean) => {
      cancelClose();
      setOpen(next);
    },
    [cancelClose],
  );
  const isHoverPointer = (event: React.PointerEvent) => event.pointerType !== "touch";

  if (avgMs == null) {
    return (
      <span className={cn("inline-flex max-w-full align-top", triggerClassName ?? "items-center")}>
        {children}
      </span>
    );
  }

  return (
    <Popover open={open} onOpenChange={handleOpenChange}>
      <PopoverTrigger asChild>
        <button
          type="button"
          aria-label={label}
          aria-expanded={open}
          aria-controls={open ? contentId : undefined}
          aria-describedby={open ? contentId : undefined}
          className={cn(
            "inline-flex max-w-full cursor-help appearance-none items-center rounded-sm border-0 bg-transparent p-0 text-left align-top font-[inherit] leading-[inherit] text-inherit focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-cyan-500",
            triggerClassName ?? "items-center",
          )}
          onPointerEnter={(event) => {
            if (!isHoverPointer(event)) return;
            cancelClose();
            setOpen(true);
          }}
          onPointerLeave={(event) => {
            if (!isHoverPointer(event)) return;
            scheduleClose();
          }}
          onPointerDown={() => {
            pointerDown.current = true;
            window.setTimeout(() => {
              pointerDown.current = false;
            }, 0);
          }}
          onFocus={(event) => {
            if (pointerDown.current) return;
            let keyboard = true;
            try {
              keyboard = event.currentTarget.matches(":focus-visible");
            } catch {
              // Older engines without :focus-visible: treat focus as keyboard.
            }
            if (!keyboard) return;
            cancelClose();
            setOpen(true);
          }}
          onBlur={(event) => {
            // Tabbing away closes; pointer interaction outside is dismissed by
            // Radix, while taps/clicks inside the panel must not close it.
            if (event.relatedTarget) scheduleClose();
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              cancelClose();
              setOpen(false);
            }
          }}
        >
          {children}
        </button>
      </PopoverTrigger>
      <PopoverContent
        id={contentId}
        role="tooltip"
        side={side}
        align={align}
        sideOffset={6}
        onOpenAutoFocus={(event) => event.preventDefault()}
        onCloseAutoFocus={(event) => event.preventDefault()}
        onPointerEnter={(event) => {
          if (!isHoverPointer(event)) return;
          cancelClose();
          setOpen(true);
        }}
        onPointerLeave={(event) => {
          if (!isHoverPointer(event)) return;
          scheduleClose();
        }}
        className="block w-auto max-w-[calc(100vw-16px)] rounded-md bg-foreground px-2.5 py-1.5 text-[11px] leading-none whitespace-nowrap text-background shadow-lg ring-0"
      >
        {label}
      </PopoverContent>
    </Popover>
  );
}
