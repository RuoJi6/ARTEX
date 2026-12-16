/**
 * Script: generate-theme-presets.ts
 *
 * This script scans the /styles/presets directory for CSS files containing theme definitions.
 * It extracts `label:`, `value:`, and primary color definitions (`--primary`) for both light and dark modes.
 * These primary colors are used to visually represent each theme in the UI (e.g., colored dots or theme previews).
 * Default theme colors are fetched from /app/globals.css.
 * All extracted metadata is injected into a marked section of the /lib/preferences/theme.ts file.
 *
 * Usage:
 * - During local development, run manually after adding any new theme preset:
 *     npm run generate:presets
 * - Ensure that each new CSS preset includes `label:` and `value:` comments.
 * - This generation step is currently automated using a Husky pre-push hook.
 * - You may optionally integrate it directly into a build step if preferred.
 */

import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";

const presetDir = path.resolve(__dirname, "../styles/presets");

if (!fs.existsSync(presetDir)) {
  console.error(`❌ Preset directory not found at: ${presetDir}`);
  process.exit(1);
}

const outputPath = path.resolve(__dirname, "../lib/preferences/theme.ts");

function extractPrimaryAfter(
  css: string,
  selectorPrefix: string,
  isDark: boolean,
  hasAttr: boolean,
): string | null {
  let searchFrom = 0;
  while (searchFrom < css.length) {
    const start = css.indexOf(selectorPrefix, searchFrom);
    if (start < 0) return null;
    if (!isDark && start >= 5 && css.slice(start - 5, start) === ".dark") {
      searchFrom = start + selectorPrefix.length;
      continue;
    }
    let pos = start + selectorPrefix.length;
    if (hasAttr) {
      const closeQuote = css.indexOf('"]', pos);
      if (closeQuote < 0) return null;
      pos = closeQuote + 2;
    }
    const openBrace = css.indexOf("{", pos);
    if (openBrace < 0) return null;
    if (!hasAttr && css.slice(pos, openBrace).trim() !== "") {
      searchFrom = start + selectorPrefix.length;
      continue;
    }
    const closeBrace = css.indexOf("}", openBrace + 1);
    if (closeBrace < 0) return null;
    const block = css.slice(openBrace + 1, closeBrace);
    const propIdx = block.indexOf("--primary:");
    if (propIdx >= 0) {
      const semiIdx = block.indexOf(";", propIdx + "--primary:".length);
      if (semiIdx >= 0) {
        return block.slice(propIdx + "--primary:".length, semiIdx).trim();
      }
    }
    searchFrom = closeBrace + 1;
  }
  return null;
}

const files = fs.readdirSync(presetDir).filter((file) => file.endsWith(".css"));

if (files.length === 0) {
  console.warn("⚠️ No preset CSS files found. Only default preset will be included.");
}

const presets = files.map((file) => {
  const filePath = path.join(presetDir, file);
  const content = fs.readFileSync(filePath, "utf8");

  const labelMatch = content.match(/label:\s*(.+)/);
  const valueMatch = content.match(/value:\s*(.+)/);

  if (!labelMatch) {
    console.warn(`⚠️ No 'label:' found in ${file}, using filename as fallback.`);
  }
  if (!valueMatch) {
    console.warn(`⚠️ No 'value:' found in ${file}, using filename as fallback.`);
  }

  const label = labelMatch?.[1]?.trim() ?? file.replace(".css", "");
  const value = valueMatch?.[1]?.trim() ?? file.replace(".css", "");

  const lightPrimary = extractPrimaryAfter(content, ':root[data-theme-preset="', false, true);
  const darkPrimary = extractPrimaryAfter(content, '.dark:root[data-theme-preset="', true, true);

  const primary = {
    light: lightPrimary ?? "",
    dark: darkPrimary ?? "",
  };

  if (!lightPrimary || !darkPrimary) {
    console.warn(`⚠️ Missing --primary for ${file} (light or dark). Check CSS syntax.`);
  }

  return { label, value, primary };
});

const globalStylesPath = path.resolve(__dirname, "../app/globals.css");

let globalContent = "";
try {
  globalContent = fs.readFileSync(globalStylesPath, "utf8");
} catch (err) {
  console.error(`❌ Could not read globals.css at ${globalStylesPath}`);
  console.error(err);
  process.exit(1);
}

const defaultLightPrimary = extractPrimaryAfter(globalContent, ":root", false, false);
const defaultDarkPrimary = extractPrimaryAfter(globalContent, ".dark", true, false);

const defaultPrimary = {
  light: defaultLightPrimary ?? "",
  dark: defaultDarkPrimary ?? "",
};

presets.unshift({ label: "Default", value: "default", primary: defaultPrimary });

const generatedBlock = `// --- generated:themePresets:start ---

export const THEME_PRESET_OPTIONS = ${JSON.stringify(presets, null, 2)} as const;

export const THEME_PRESET_VALUES = THEME_PRESET_OPTIONS.map((p) => p.value);

export type ThemePreset = (typeof THEME_PRESET_OPTIONS)[number]["value"];

// --- generated:themePresets:end ---`;

const fileContent = fs.readFileSync(outputPath, "utf8");

const updated = fileContent.replace(
  /\/\/ --- generated:themePresets:start ---[\s\S]*?\/\/ --- generated:themePresets:end ---/,
  generatedBlock,
);

function main() {
  const biomeBin = require.resolve("@biomejs/biome/bin/biome");
  const formatted = execFileSync(process.execPath, [biomeBin, "format", "--stdin-file-path", outputPath], {
    input: updated,
    encoding: "utf8",
  });

  if (formatted === fileContent) {
    console.log("ℹ️  No changes in theme.ts");
    return;
  }

  fs.writeFileSync(outputPath, formatted);
  console.log("✅ theme.ts updated with new theme presets");
}

try {
  main();
} catch (err) {
  console.error("❌ Unexpected error while generating theme presets:", err);
  process.exit(1);
}
