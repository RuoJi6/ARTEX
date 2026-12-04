"use client";

import * as React from "react";

import { BrainCircuitIcon, FlaskConicalIcon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

import { SettingRow, SettingsSectionCard } from "./settings-primitives";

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
