"use client";

import * as React from "react";

import { CrosshairIcon } from "lucide-react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { localizedError } from "@/i18n/errors";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { api } from "@/lib/api";

export default function XunjianPage() {
  const { t } = useLiveTranslation();
  const router = useRouter();
  const [target, setTarget] = React.useState("");
  const [starting, setStarting] = React.useState(false);
  const [limits, setLimits] = React.useState<{ scout: number; attacker: number; critical: number } | null>(null);

  React.useEffect(() => {
    api
      .settings()
      .then((s) =>
        setLimits({
          scout: typeof s.xunjian_scout_limit === "number" ? s.xunjian_scout_limit : 10,
          attacker: typeof s.xunjian_attacker_limit === "number" ? s.xunjian_attacker_limit : 30,
          critical: typeof s.xunjian_critical_attacker_limit === "number" ? s.xunjian_critical_attacker_limit : 30,
        }),
      )
      .catch(() => setLimits(null));
  }, []);

  const start = async () => {
    const value = target.trim();
    if (!value || starting) return;
    setStarting(true);
    try {
      const name = t("xunjian.conversationTitle", { target: value });
      const task = await api.createTask({
        name,
        description: value,
        goal: "xunjian 全维度巡查 " + value,
        xunjianMode: true,
      });
      await api.chat(value, String(task.id));
      router.push(`/function/tasks/detail?id=${encodeURIComponent(task.id)}`);
    } catch (e) {
      toast.error(t("xunjian.startFailed") + localizedError(e, t));
      setStarting(false);
    }
  };

  return (
    <div className="mx-auto flex w-full max-w-2xl flex-col gap-6 p-4 md:p-6">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <CrosshairIcon className="size-5" />
            {t("xunjian.title")}
          </CardTitle>
          <CardDescription>{t("xunjian.description")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid gap-2">
            <Label htmlFor="xunjian-target">{t("xunjian.target")}</Label>
            <Input
              id="xunjian-target"
              placeholder="cambodiapost.com.kh"
              value={target}
              onChange={(e) => setTarget(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") void start();
              }}
              disabled={starting}
            />
            <p className="text-muted-foreground text-xs">{t("xunjian.targetHelp")}</p>
            {limits ? (
              <p className="text-muted-foreground text-xs">
                {t("xunjian.limits", {
                  scout: limits.scout,
                  attacker: limits.attacker,
                  critical: limits.critical,
                })}
              </p>
            ) : null}
          </div>
          <div className="flex justify-end">
            <Button onClick={() => void start()} disabled={starting || !target.trim()}>
              {starting ? t("xunjian.starting") : t("xunjian.start")}
            </Button>
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
