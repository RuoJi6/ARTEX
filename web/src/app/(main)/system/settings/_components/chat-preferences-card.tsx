"use client";

import { KeyboardIcon } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useLiveTranslation } from "@/i18n/use-live-translation";
import { CHAT_SEND_MODE_OPTIONS, type ChatSendMode, setChatSendMode, useChatSendMode } from "@/lib/chat-send-mode";

import { SettingRow, SettingsSectionCard } from "./settings-primitives";

export function ChatPreferencesCard() {
  const { t } = useLiveTranslation();
  const sendMode = useChatSendMode();

  return (
    <SettingsSectionCard
      icon={KeyboardIcon}
      title={t("settings.chatSendShortcut")}
      badge={
        <Badge variant="outline" className="font-normal text-[11px]">
          {t("settings.localScopeBadge")}
        </Badge>
      }
      description={
        <>
          {t("settings.chatSendShortcutHelp")}
          <br />
          {t("settings.preferenceScopeStart")}
          <b>{t("settings.browserOnly")}</b>
          {t("settings.preferenceScopeEnd")}
        </>
      }
    >
      <SettingRow
        htmlFor="chat-send-mode"
        title={t("settings.sendMode")}
        control={
          <Select value={sendMode} onValueChange={(v) => setChatSendMode(v as ChatSendMode)}>
            <SelectTrigger id="chat-send-mode" className="w-72">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {CHAT_SEND_MODE_OPTIONS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {t(`settings.sendMode.${option.value}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        }
      />
    </SettingsSectionCard>
  );
}
