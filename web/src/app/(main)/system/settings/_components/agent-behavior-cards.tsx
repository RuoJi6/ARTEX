"use client";

import * as React from "react";

import { AlertTriangleIcon, BrainCircuitIcon, FlaskConicalIcon, ShieldAlertIcon, ShieldCheckIcon } from "lucide-react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Switch } from "@/components/ui/switch";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

import { SettingRow, SettingsSectionCard } from "./settings-primitives";

export function ProhibitedTargetsCard({
  loaded,
  prohibitedTargetsEnabled,
  onSettingsUpdated,
}: {
  loaded: boolean;
  prohibitedTargetsEnabled: boolean;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [enabledVal, setEnabledVal] = React.useState(prohibitedTargetsEnabled);
  const [saving, setSaving] = React.useState(false);
  const [confirmOpen, setConfirmOpen] = React.useState(false);
  const [checkAuth, setCheckAuth] = React.useState(false);
  const [checkScope, setCheckScope] = React.useState(false);
  const [checkLiability, setCheckLiability] = React.useState(false);

  React.useEffect(() => {
    setEnabledVal(prohibitedTargetsEnabled);
  }, [prohibitedTargetsEnabled]);

  const resetChecks = React.useCallback(() => {
    setCheckAuth(false);
    setCheckScope(false);
    setCheckLiability(false);
  }, []);

  const handleOpenChange = (open: boolean) => {
    if (saving) return;
    setConfirmOpen(open);
    if (!open) {
      resetChecks();
    }
  };

  const handleSwitchChange = (next: boolean) => {
    if (!next) {
      resetChecks();
      setConfirmOpen(true);
      return;
    }
    setEnabledVal(true);
    setSaving(true);
    api
      .setSettings({ prohibited_targets_enabled: true })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(t("settings.prohibitedTargetsEnabled"));
      })
      .catch((e) => {
        setEnabledVal(false);
        toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
      })
      .finally(() => setSaving(false));
  };

  const confirmDisable = async () => {
    if (!checkAuth || !checkScope || !checkLiability || saving) return;
    setSaving(true);
    try {
      const updated = await api.setSettings({ prohibited_targets_enabled: false });
      setEnabledVal(false);
      onSettingsUpdated(updated);
      setConfirmOpen(false);
      resetChecks();
      toast.warning(t("settings.prohibitedTargetsDisabled"));
    } catch (e) {
      toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
    } finally {
      setSaving(false);
    }
  };

  const allConfirmed = checkAuth && checkScope && checkLiability;

  return (
    <>
      <SettingsSectionCard
        icon={ShieldCheckIcon}
        title={t("settings.prohibitedTargetsTitle")}
        badge={
          <Badge variant={enabledVal ? "default" : "destructive"}>
            {enabledVal ? t("settings.status.on") : t("settings.status.off")}
          </Badge>
        }
        description={t("settings.prohibitedTargetsHelp")}
      >
        <SettingRow
          htmlFor="prohibited-targets-enabled"
          title={t("settings.prohibitedTargetsSwitch")}
          badge={
            <Badge variant={enabledVal ? "outline" : "destructive"} className="font-normal text-[11px]">
              {enabledVal ? t("settings.prohibitedTargetsOn") : t("settings.prohibitedTargetsOff")}
            </Badge>
          }
          description={t("settings.prohibitedTargetsSwitchHelp")}
          control={
            <Switch
              id="prohibited-targets-enabled"
              checked={enabledVal}
              disabled={!loaded || saving}
              onCheckedChange={handleSwitchChange}
            />
          }
        />

        {!enabledVal ? (
          <div className="mt-3 flex items-start gap-2 rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-destructive text-xs leading-relaxed">
            <AlertTriangleIcon className="mt-0.5 size-4 shrink-0" />
            <p>{t("settings.prohibitedTargetsOffBanner")}</p>
          </div>
        ) : null}
      </SettingsSectionCard>

      <AlertDialog open={confirmOpen} onOpenChange={handleOpenChange}>
        <AlertDialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-lg">
          <AlertDialogHeader>
            <AlertDialogTitle className="flex items-center gap-2 text-destructive">
              <AlertTriangleIcon className="size-5 shrink-0" />
              <span>{t("settings.prohibitedTargetsDisableTitle")}</span>
            </AlertDialogTitle>
            <AlertDialogDescription asChild>
              <div className="space-y-3 text-left text-foreground/90 text-xs leading-relaxed">
                <p className="text-muted-foreground">{t("settings.prohibitedTargetsDisableIntro")}</p>

                <div className="space-y-2 rounded-md border border-amber-500/40 bg-amber-500/10 p-3 text-amber-950 dark:text-amber-200">
                  <p className="font-semibold text-xs">{t("settings.prohibitedTargetsLegalTitle")}</p>
                  <ul className="list-disc space-y-1.5 pl-4">
                    <li>{t("settings.prohibitedTargetsLegalLaw")}</li>
                    <li>{t("settings.prohibitedTargetsLegalAuth")}</li>
                    <li>{t("settings.prohibitedTargetsLegalNoUnauthorized")}</li>
                    <li>{t("settings.prohibitedTargetsLegalLiability")}</li>
                  </ul>
                </div>

                <div className="space-y-2.5 rounded-md border bg-muted/30 p-3">
                  <label htmlFor="prohibited-targets-check-auth" className="flex cursor-pointer items-start gap-2.5">
                    <Checkbox
                      id="prohibited-targets-check-auth"
                      checked={checkAuth}
                      disabled={saving}
                      onCheckedChange={(checked) => setCheckAuth(checked === true)}
                      className="mt-0.5"
                    />
                    <span className="text-foreground leading-snug">{t("settings.prohibitedTargetsCheckAuth")}</span>
                  </label>

                  <label htmlFor="prohibited-targets-check-scope" className="flex cursor-pointer items-start gap-2.5">
                    <Checkbox
                      id="prohibited-targets-check-scope"
                      checked={checkScope}
                      disabled={saving}
                      onCheckedChange={(checked) => setCheckScope(checked === true)}
                      className="mt-0.5"
                    />
                    <span className="text-foreground leading-snug">{t("settings.prohibitedTargetsCheckScope")}</span>
                  </label>

                  <label
                    htmlFor="prohibited-targets-check-liability"
                    className="flex cursor-pointer items-start gap-2.5"
                  >
                    <Checkbox
                      id="prohibited-targets-check-liability"
                      checked={checkLiability}
                      disabled={saving}
                      onCheckedChange={(checked) => setCheckLiability(checked === true)}
                      className="mt-0.5"
                    />
                    <span className="text-foreground leading-snug">
                      {t("settings.prohibitedTargetsCheckLiability")}
                    </span>
                  </label>
                </div>
              </div>
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={saving}>{t("settings.prohibitedTargetsKeepOn")}</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={!allConfirmed || saving}
              onClick={(event) => {
                event.preventDefault();
                void confirmDisable();
              }}
            >
              {saving ? t("settings.prohibitedTargetsDisabling") : t("settings.prohibitedTargetsConfirmDisable")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

export function ConstraintsCard({
  loaded,
  injectPlanner,
  injectWorker,
  onSettingsUpdated,
}: {
  loaded: boolean;
  injectPlanner: boolean;
  injectWorker: boolean;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [plannerVal, setPlannerVal] = React.useState(injectPlanner);
  const [workerVal, setWorkerVal] = React.useState(injectWorker);

  React.useEffect(() => {
    setPlannerVal(injectPlanner);
  }, [injectPlanner]);
  React.useEffect(() => {
    setWorkerVal(injectWorker);
  }, [injectWorker]);

  const togglePlanner = (v: boolean) => {
    setPlannerVal(v);
    api
      .setSettings({ constraints_inject_planner: v })
      .then(onSettingsUpdated)
      .catch(() => setPlannerVal(!v));
  };

  const toggleWorker = (v: boolean) => {
    setWorkerVal(v);
    api
      .setSettings({ constraints_inject_worker: v })
      .then(onSettingsUpdated)
      .catch(() => setWorkerVal(!v));
  };

  return (
    <SettingsSectionCard
      icon={ShieldAlertIcon}
      title={t("settings.constraintInjection")}
      description={
        <>
          {t("settings.constraintHelpStart")}
          <b>{t("settings.constraints")}</b>
          {t("settings.constraintHelpMiddle")}
          <br />
          {t("settings.constraintTargetsStart")}
          <b>{t("settings.planner")}</b>
          {t("settings.and")}
          <b>{t("settings.worker")}</b>
          {t("settings.constraintTargetsEnd")}
        </>
      }
      contentClassName="divide-y"
    >
      <SettingRow
        htmlFor="inject-planner"
        title={t("settings.injectPlanner")}
        badge={
          <Badge variant={plannerVal ? "outline" : "secondary"} className="font-normal text-[11px]">
            {plannerVal ? t("settings.status.on") : t("settings.status.off")}
          </Badge>
        }
        control={<Switch id="inject-planner" checked={plannerVal} disabled={!loaded} onCheckedChange={togglePlanner} />}
      />
      <SettingRow
        htmlFor="inject-worker"
        title={t("settings.injectWorker")}
        badge={
          <Badge variant={workerVal ? "outline" : "secondary"} className="font-normal text-[11px]">
            {workerVal ? t("settings.status.on") : t("settings.status.off")}
          </Badge>
        }
        control={<Switch id="inject-worker" checked={workerVal} disabled={!loaded} onCheckedChange={toggleWorker} />}
      />
    </SettingsSectionCard>
  );
}

export function IntelligenceCard({
  loaded,
  intelligenceEnabled,
  credentialAgent,
  credentialBinding,
  onSettingsUpdated,
}: {
  loaded: boolean;
  intelligenceEnabled: boolean;
  credentialAgent: boolean;
  credentialBinding: boolean;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [savingIntelligence, setSavingIntelligence] = React.useState(false);
  const [savingCredentials, setSavingCredentials] = React.useState(false);

  const toggleIntelligence = async (value: boolean) => {
    setSavingIntelligence(true);
    try {
      const updated = await api.setSettings({ task_intelligence_enabled: value });
      onSettingsUpdated(updated);
      toast.success(value ? t("settings.autoRecordEnabled") : t("settings.autoRecordDisabled"));
    } catch (error) {
      toast.error(t("settings.saveFailedPrefix") + localizedError(error, t));
    } finally {
      setSavingIntelligence(false);
    }
  };

  const saveCredentialOptions = async (patch: Partial<Settings>) => {
    setSavingCredentials(true);
    try {
      const updated = await api.setSettings(patch);
      onSettingsUpdated(updated);
      toast.success(t("settings.credentialsSaved"));
    } catch (e) {
      toast.error(t("settings.saveFailedPrefix") + localizedError(e, t));
    } finally {
      setSavingCredentials(false);
    }
  };

  return (
    <SettingsSectionCard
      icon={BrainCircuitIcon}
      title={t("settings.intelligence")}
      badge={
        <Badge variant={intelligenceEnabled ? "default" : "secondary"}>
          {intelligenceEnabled ? t("settings.status.on") : t("settings.status.off")}
        </Badge>
      }
      description={t("settings.intelligenceHelp")}
      contentClassName="divide-y"
    >
      <SettingRow
        htmlFor="task-intelligence"
        title={t("settings.autoRecord")}
        description={t("settings.autoRecordHelp")}
        control={
          <Switch
            id="task-intelligence"
            checked={intelligenceEnabled}
            disabled={!loaded || savingIntelligence || savingCredentials}
            onCheckedChange={(value) => void toggleIntelligence(value)}
          />
        }
      />
      <SettingRow
        htmlFor="credential-agent"
        title={t("settings.credentialAgent")}
        description={t("settings.credentialAgentHelp")}
        indented
        control={
          <Switch
            id="credential-agent"
            checked={credentialAgent}
            disabled={!loaded || savingCredentials || savingIntelligence || !intelligenceEnabled}
            onCheckedChange={(value) => void saveCredentialOptions({ credential_agent_enabled: value })}
          />
        }
      />
      {credentialAgent ? (
        <SettingRow
          htmlFor="credential-traffic"
          title={t("settings.bindTraffic")}
          description={t("settings.bindTrafficHelp")}
          indented
          control={
            <Switch
              id="credential-traffic"
              checked={credentialBinding}
              disabled={!loaded || savingCredentials}
              onCheckedChange={(value) => void saveCredentialOptions({ credential_traffic_binding: value })}
            />
          }
        />
      ) : null}
    </SettingsSectionCard>
  );
}

export function AutomationExperimentalCard({
  loaded,
  taskAutoTitleEnabled,
  chatAutoTitleEnabled,
  noaCompaction,
  onSettingsUpdated,
}: {
  loaded: boolean;
  taskAutoTitleEnabled: boolean;
  chatAutoTitleEnabled: boolean;
  noaCompaction: boolean;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [taskTitleVal, setTaskTitleVal] = React.useState(taskAutoTitleEnabled);
  const [chatTitleVal, setChatTitleVal] = React.useState(chatAutoTitleEnabled);
  const [noaVal, setNoaVal] = React.useState(noaCompaction);

  React.useEffect(() => {
    setTaskTitleVal(taskAutoTitleEnabled);
  }, [taskAutoTitleEnabled]);
  React.useEffect(() => {
    setChatTitleVal(chatAutoTitleEnabled);
  }, [chatAutoTitleEnabled]);
  React.useEffect(() => {
    setNoaVal(noaCompaction);
  }, [noaCompaction]);

  const toggleAutoTitle = (key: "task_auto_title_enabled" | "chat_auto_title_enabled", value: boolean) => {
    const setter = key === "task_auto_title_enabled" ? setTaskTitleVal : setChatTitleVal;
    const patch: Partial<Settings> =
      key === "task_auto_title_enabled" ? { task_auto_title_enabled: value } : { chat_auto_title_enabled: value };
    setter(value);
    api
      .setSettings(patch)
      .then(onSettingsUpdated)
      .catch((e) => {
        setter(!value);
        toast.error(t("settings.saveFailedPrefix") + localizedError(e, t));
      });
  };

  const toggleNoa = (v: boolean) => {
    setNoaVal(v);
    api
      .setSettings({ noa_compaction: v })
      .then((s) => {
        onSettingsUpdated(s);
        toast.success(v ? t("settings.noaEnabled") : t("settings.noaDisabled"));
      })
      .catch((e) => {
        setNoaVal(!v);
        toast.error(t("settings.saveFailed", { message: localizedError(e, t) }));
      });
  };

  return (
    <SettingsSectionCard
      icon={FlaskConicalIcon}
      title={t("settings.automationTitle")}
      description={t("settings.automationHelp")}
      contentClassName="divide-y"
    >
      <SettingRow
        htmlFor="task-auto-title"
        title={t("settings.taskNames")}
        description={t("settings.taskNamesHelp")}
        control={
          <Switch
            id="task-auto-title"
            checked={taskTitleVal}
            disabled={!loaded}
            onCheckedChange={(value) => toggleAutoTitle("task_auto_title_enabled", value)}
          />
        }
      />
      <SettingRow
        htmlFor="chat-auto-title"
        title={t("settings.chatTitles")}
        description={t("settings.chatTitlesHelp")}
        control={
          <Switch
            id="chat-auto-title"
            checked={chatTitleVal}
            disabled={!loaded}
            onCheckedChange={(value) => toggleAutoTitle("chat_auto_title_enabled", value)}
          />
        }
      />
      <SettingRow
        htmlFor="noa-compaction"
        title={t("settings.noa")}
        badge={
          <Badge
            variant="outline"
            className="border-amber-500/40 font-normal text-[11px] text-amber-600 dark:text-amber-400"
          >
            {t("settings.experimentalBadge")}
          </Badge>
        }
        description={
          <>
            {t("settings.experimentalHelp")}
            <br />
            <b>{t("settings.noa")}</b>
            {t("settings.noaHelpStart")}
            <b>{t("settings.noaAgentTypes")}</b>
            {t("settings.noaHelpEnd")}
          </>
        }
        control={<Switch id="noa-compaction" checked={noaVal} disabled={!loaded} onCheckedChange={toggleNoa} />}
      />
    </SettingsSectionCard>
  );
}
