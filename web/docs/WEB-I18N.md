# Web i18n conventions (align with iOS)

- iOS uses **English source strings as keys** (`L10n("...")`), `{0}` interpolation, missing key → English key. Web mirrors this.
- Use `const { t } = useI18n()` from `@/components/i18n/i18n-provider`.
- Wrap every **user-facing** string: JSX text, `placeholder`, `title`, `aria-label`, `alt`, button/option labels, toast/error/empty states, confirmations, helper text.
- Do not translate: classNames, URLs, API paths, JSON keys, schema.org values, IDs, email addresses, code identifiers, product name `NoteToOffer`, format names (`ATS`, `PDF`, `DOCX`, `H-1B`), or API-returned content.
- Keep English source as the key exactly as shown. For interpolation use `t("Credits left: {0}", n)`.
- For plural/conditional copy, use separate keys rather than string concatenation.
- Dates/numbers already use `setFormatLocale()` globally; do not hardcode `toLocaleDateString("zh-CN")`.
- Only edit files assigned to you. Do not edit `lib/i18n/messages/zh-Hans.json` or other batches.
- Write your mapping to `lib/i18n/fragments/<batch>.json` as `{ "English key": "中文", ... }`.
  Prefer an exact translation from `../ios/PivotPath/Resources/Localization/zh-Hans.json` when the key matches.
  Otherwise translate naturally, concise product Chinese, preserving `{0}` placeholders.
- Do not change logic, styles, API payloads, routing, or tests. Keep the app compiling.
- If a file is a server component (no `"use client"`) and cannot use hooks, report it instead of forcing a conversion, unless the task explicitly says to split it.
