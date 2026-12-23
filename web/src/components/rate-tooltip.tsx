"use client";

import * as React from "react";

import { Tooltip, TooltipContent, TooltipTrigger } from "@/components/ui/tooltip";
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
// It uses the same project Tooltip primitive/content as the token metrics hint
// (same dark surface, 12px text, arrow, default top placement) so every inline
// metric in a row gets the same hover-hint treatment. Click/tap is layered on
// via controlled open state so touch users get the hint too.
// When the field is absent/null or there are no TTFT samples, children render
// as a plain non-interactive element (no overlay, no tab stop).
export function RateTooltip({
  rate,
  triggerClassName,
  children,
}: {
  rate?: Partial<RateStats> | null;
  triggerClassName?: string;
  children: React.ReactNode;
}) {
  const { ui } = useUITranslation();
  const avgMs = ttftAvgMs(normalizeRateStats(rate));
  const label = avgMs == null ? "" : ui("overview.tpsTtftAvg", { value: formatTtftMs(avgMs) });
  const [open, setOpen] = React.useState(false);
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
    <Tooltip open={open} onOpenChange={handleOpenChange}>
      <TooltipTrigger asChild>
        <button
          type="button"
          aria-label={label}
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
            if (event.relatedTarget) scheduleClose();
          }}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              cancelClose();
              setOpen(false);
            }
          }}
          onClick={(event) => {
            // Radix Tooltip opens on hover/focus only. Keep tap/click support
            // by holding it open here; its built-in outside/Escape/leave logic
            // still closes it. Note touch tapping also fires a synthesized focus
            // which Radix handles as an open, so this must force-open (not toggle)
            // or the click would immediately flip that focus-open back to closed.
            // preventDefault stops Radix's click-to-close handler from undoing it.
            event.preventDefault();
            cancelClose();
            setOpen(true);
          }}
        >
          {children}
        </button>
      </TooltipTrigger>
      <TooltipContent
        onPointerEnter={(event) => {
          if (!isHoverPointer(event)) return;
          cancelClose();
          setOpen(true);
        }}
        onPointerLeave={(event) => {
          if (!isHoverPointer(event)) return;
          scheduleClose();
        }}
      >
        {label}
      </TooltipContent>
    </Tooltip>
  );
}
