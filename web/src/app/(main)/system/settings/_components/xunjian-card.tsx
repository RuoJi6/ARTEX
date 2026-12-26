"use client";

import * as React from "react";

import { CrosshairIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";
import type { Settings } from "@/lib/types";

import { SettingRow, SettingsSectionCard } from "./settings-primitives";

export function XunjianCard({
  loaded,
  scoutLimit,
  attackerLimit,
  criticalLimit,
  promptTemplate,
  onSettingsUpdated,
}: {
  loaded: boolean;
  scoutLimit: number;
  attackerLimit: number;
  criticalLimit: number;
  promptTemplate: string;
  onSettingsUpdated: (s: Settings) => void;
}) {
  const { t } = useLiveTranslation();
  const [scout, setScout] = React.useState(String(scoutLimit));
  const [attacker, setAttacker] = React.useState(String(attackerLimit));
  const [critical, setCritical] = React.useState(String(criticalLimit));
  const [template, setTemplate] = React.useState(promptTemplate);
  const [saving, setSaving] = React.useState(false);

  React.useEffect(() => {
    setScout(String(scoutLimit));
  }, [scoutLimit]);
  React.useEffect(() => {
    setAttacker(String(attackerLimit));
  }, [attackerLimit]);
  React.useEffect(() => {
    setCritical(String(criticalLimit));
  }, [criticalLimit]);
  React.useEffect(() => {
    setTemplate(promptTemplate);
  }, [promptTemplate]);

  const save = () => {
    const s = Number.parseInt(scout, 10);
    const a = Number.parseInt(attacker, 10);
    const c = Number.parseInt(critical, 10);
    if (
      !Number.isFinite(s) || s < 1 || s > 200 ||
      !Number.isFinite(a) || a < 1 || a > 200 ||
      !Number.isFinite(c) || c < 1 || c > 200
    ) {
      toast.error(t("settings.xunjianInvalid"));
      return;
    }
    setSaving(true);
    api
      .setSettings({
        xunjian_scout_limit: s,
        xunjian_attacker_limit: a,
        xunjian_critical_attacker_limit: c,
        xunjian_prompt_template: template,
      })
      .then((updated) => {
        onSettingsUpdated(updated);
        toast.success(t("settings.xunjianSaved"));
      })
      .catch((e) => toast.error(t("settings.saveFailed", { message: localizedError(e, t) })))
      .finally(() => setSaving(false));
  };

  return (
    <SettingsSectionCard icon={CrosshairIcon} title={t("settings.xunjian")} description={t("settings.xunjianHelp")}>
      <SettingRow
        htmlFor="xunjian-scout-limit"
        title={t("settings.xunjianScout")}
        description={t("settings.xunjianScoutHelp")}
        control={
          <Input
            id="xunjian-scout-limit"
            type="number"
            min={1}
            max={200}
            className="w-28"
            value={scout}
            disabled={!loaded || saving}
            onChange={(e) => setScout(e.target.value)}
          />
        }
      />
      <SettingRow
        htmlFor="xunjian-attacker-limit"
        title={t("settings.xunjianAttacker")}
        description={t("settings.xunjianAttackerHelp")}
        control={
          <Input
            id="xunjian-attacker-limit"
            type="number"
            min={1}
            max={200}
            className="w-28"
            value={attacker}
            disabled={!loaded || saving}
            onChange={(e) => setAttacker(e.target.value)}
          />
        }
      />
      <SettingRow
        htmlFor="xunjian-critical-limit"
        title={t("settings.xunjianCritical")}
        description={t("settings.xunjianCriticalHelp")}
        control={
          <Input
            id="xunjian-critical-limit"
            type="number"
            min={1}
            max={200}
            className="w-28"
            value={critical}
            disabled={!loaded || saving}
            onChange={(e) => setCritical(e.target.value)}
          />
        }
      />
      <div className="grid gap-2 border-t pt-4">
        <Label htmlFor="xunjian-prompt-template">{t("settings.xunjianTemplate")}</Label>
        <Textarea
          id="xunjian-prompt-template"
          className="min-h-56 font-mono text-xs"
          value={template}
          disabled={!loaded || saving}
          onChange={(e) => setTemplate(e.target.value)}
        />
        <p className="text-muted-foreground text-xs">{t("settings.xunjianTemplateHelp")}</p>
      </div>
      <div className="flex justify-end pt-3">
        <Button onClick={save} disabled={!loaded || saving}>
          {t("settings.save")}
        </Button>
      </div>
    </SettingsSectionCard>
  );
}
