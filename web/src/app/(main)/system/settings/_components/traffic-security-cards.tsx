"use client";

import * as React from "react";

import Link from "next/link";

import { CameraIcon, ExternalLinkIcon, RadioTowerIcon, ShieldIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

import { SettingRow, SettingsSectionCard } from "./settings-primitives";

export function TrafficRecordingCard({
  loaded,
  trafficCapture,
  agentTrafficBinding,
  onSettingsUpdated,
}: {
  loaded: boolean;
  trafficCapture: boolean;
  agentTrafficBinding: boolean;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [savingCapture, setSavingCapture] = React.useState(false);
  const [savingBinding, setSavingBinding] = React.useState(false);
  const [captureVal, setCaptureVal] = React.useState(trafficCapture);
  const [bindingVal, setBindingVal] = React.useState(agentTrafficBinding);

  React.useEffect(() => {
    setCaptureVal(trafficCapture);
  }, [trafficCapture]);

  React.useEffect(() => {
    setBindingVal(agentTrafficBinding);
  }, [agentTrafficBinding]);

  const toggleTraffic = (v: boolean) => {
    setCaptureVal(v);
    setSavingCapture(true);
    api
      .setSettings({ traffic_capture: v })
      .then((s) => {
        onSettingsUpdated(s);
      })
      .catch(() => setCaptureVal(!v))
      .finally(() => setSavingCapture(false));
  };

  const toggleBinding = (v: boolean) => {
    setBindingVal(v);
    setSavingBinding(true);
    api
      .setSettings({ agent_traffic_binding: v })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(v ? t("settings.trafficBindingEnabled") : t("settings.trafficBindingDisabled"));
      })
      .catch((e) => {
        setBindingVal(!v);
        toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
      })
      .finally(() => setSavingBinding(false));
  };

  return (
    <SettingsSectionCard
      icon={RadioTowerIcon}
      title={t("settings.trafficRecordingTitle")}
      badge={
        <Badge variant={captureVal ? "default" : "secondary"}>
          {captureVal ? t("settings.status.on") : t("settings.status.off")}
        </Badge>
      }
      description={t("settings.trafficRecordingHelp")}
    >
      <div className="divide-y">
        <SettingRow
          htmlFor="traffic-capture"
          title={t("settings.trafficCapture")}
          badge={
            <Badge variant={captureVal ? "outline" : "secondary"} className="font-normal text-[11px]">
              {captureVal ? t("settings.captureOn") : t("settings.captureOff")}
            </Badge>
          }
          description={
            <>
              {t("settings.trafficCaptureHelp")}
              <br />
              {t("settings.trafficCaptureOffStart")}
              <b>{t("settings.willNot")}</b>
              {t("settings.trafficCaptureOffMiddle")}
              <b>{t("settings.doNotContain")}</b>
              {t("settings.trafficCaptureOffEnd")}
            </>
          }
          control={
            <Switch
              id="traffic-capture"
              checked={captureVal}
              disabled={!loaded || savingCapture}
              onCheckedChange={toggleTraffic}
            />
          }
        />

        <SettingRow
          htmlFor="agent-traffic-binding"
          title={t("settings.trafficBinding")}
          descriptionId="agent-traffic-binding-description"
          badge={
            <Badge variant={bindingVal ? "outline" : "secondary"} className="font-normal text-[11px]">
              {bindingVal ? t("settings.bindingOn") : t("settings.bindingOff")}
            </Badge>
          }
          description={
            <>
              {t("settings.trafficBindingHelp")}
              <b>{t("settings.trafficBindingCost")}</b>
              <br />
              {t("settings.trafficBindingDetails")}
            </>
          }
          control={
            <Switch
              id="agent-traffic-binding"
              aria-describedby="agent-traffic-binding-description"
              checked={bindingVal}
              disabled={!loaded || savingBinding}
              onCheckedChange={toggleBinding}
            />
          }
        />
      </div>

      <p className="mt-3 rounded-md border bg-muted/30 px-3 py-2 text-muted-foreground text-xs">
        {t("settings.storeErrorTrafficHint")}
      </p>
    </SettingsSectionCard>
  );
}

export function BrowserSecurityCard({
  loaded,
  browserScreenshot,
  browserScreenshotTimestamp,
  opsecEnabled,
  onSettingsUpdated,
}: {
  loaded: boolean;
  browserScreenshot: boolean;
  browserScreenshotTimestamp: boolean;
  opsecEnabled: boolean;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [saving, setSaving] = React.useState(false);
  const [screenshotVal, setScreenshotVal] = React.useState(browserScreenshot);
  const [timestampVal, setTimestampVal] = React.useState(browserScreenshotTimestamp);
  const [opsecVal, setOpsecVal] = React.useState(opsecEnabled);

  React.useEffect(() => {
    setScreenshotVal(browserScreenshot);
  }, [browserScreenshot]);
  React.useEffect(() => {
    setTimestampVal(browserScreenshotTimestamp);
  }, [browserScreenshotTimestamp]);
  React.useEffect(() => {
    setOpsecVal(opsecEnabled);
  }, [opsecEnabled]);

  const toggleBrowserScreenshot = (v: boolean) => {
    setScreenshotVal(v);
    setSaving(true);
    api
      .setSettings({ browser_screenshot_enabled: v })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(v ? t("settings.screenshotsEnabled") : t("settings.screenshotsDisabled"));
      })
      .catch((e) => {
        setScreenshotVal(!v);
        toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
      })
      .finally(() => setSaving(false));
  };

  const toggleBrowserScreenshotTimestamp = (v: boolean) => {
    setTimestampVal(v);
    setSaving(true);
    api
      .setSettings({ browser_screenshot_timestamp_enabled: v })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(v ? t("settings.timestampsEnabled") : t("settings.timestampsDisabled"));
      })
      .catch((e) => {
        setTimestampVal(!v);
        toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
      })
      .finally(() => setSaving(false));
  };

  const toggleOpsec = (v: boolean) => {
    setOpsecVal(v);
    setSaving(true);
    api
      .setSettings({ opsec_enabled: v })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(v ? t("settings.opsecEnabled") : t("settings.opsecDisabled"));
      })
      .catch((e) => {
        setOpsecVal(!v);
        toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
      })
      .finally(() => setSaving(false));
  };

  return (
    <SettingsSectionCard
      icon={CameraIcon}
      title={t("settings.browserSecurity")}
      description={t("settings.browserSecurityHelp")}
      contentClassName="divide-y"
    >
      <SettingRow
        htmlFor="browser-screenshot"
        title={t("settings.browserScreenshots")}
        description={t("settings.browserScreenshotsHelp")}
        control={
          <Switch
            id="browser-screenshot"
            checked={screenshotVal}
            disabled={!loaded || saving}
            onCheckedChange={toggleBrowserScreenshot}
          />
        }
      />
      <SettingRow
        htmlFor="browser-screenshot-timestamp"
        title={t("settings.screenshotTimestamp")}
        description={t("settings.screenshotTimestampHelp")}
        indented
        control={
          <Switch
            id="browser-screenshot-timestamp"
            checked={timestampVal}
            disabled={!loaded || saving}
            onCheckedChange={toggleBrowserScreenshotTimestamp}
          />
        }
      />
      <SettingRow
        htmlFor="opsec-enabled"
        title={t("settings.opsec")}
        badge={
          opsecVal ? (
            <Badge variant="default" className="text-[11px]">
              {t("settings.status.on")}
            </Badge>
          ) : null
        }
        description={t("settings.opsecHelp")}
        control={
          <Switch id="opsec-enabled" checked={opsecVal} disabled={!loaded || saving} onCheckedChange={toggleOpsec} />
        }
      />
    </SettingsSectionCard>
  );
}

export function ProxyShortcutCard({
  proxyPoolCount,
  globalProxySummary,
}: {
  proxyPoolCount: number;
  globalProxySummary: string;
}) {
  const { t } = useLiveTranslation();
  let statusLabel = t("settings.proxyUnconfigured");
  if (proxyPoolCount > 0) {
    statusLabel = `${t("settings.proxyPool")} (${proxyPoolCount})`;
  } else if (globalProxySummary.trim()) {
    statusLabel = t("settings.proxyConfigured");
  }

  return (
    <SettingsSectionCard
      icon={ShieldIcon}
      title={t("settings.globalProxy")}
      badge={
        <Badge variant={proxyPoolCount > 0 || globalProxySummary.trim() ? "default" : "secondary"}>{statusLabel}</Badge>
      }
      description={t("settings.proxyMovedDesc")}
      action={
        <Button type="button" variant="outline" size="sm" asChild>
          <Link href="/system/proxy" className="gap-1.5">
            {t("settings.openProxyPage")}
            <ExternalLinkIcon className="size-3.5" />
          </Link>
        </Button>
      }
    >
      <p className="text-muted-foreground text-xs">{t("settings.storeErrorTrafficHint")}</p>
    </SettingsSectionCard>
  );
}
