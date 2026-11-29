import type { Unit } from "./types";

/**
 * P1 uses bracketed placeholders such as [CONFIRM: team size] and
 * [ADD VERIFIED METRIC: conversion lift]. The export gate must be conservative:
 * any bracketed fact/confirmation marker blocks export until the user fills it.
 */
const PLACEHOLDER_PATTERN =
  /\[(?:CONFIRM|ADD VERIFIED METRIC|ADD METRIC|VERIFY|FILL IN|FACT|SUGGEST|suggest|TODO|TBD)(?::|\s)[^\]\n]{0,180}\]/g;

export interface Placeholder {
  token: string;
  kind: string;
  label: string;
  count: number;
}

function pattern(): RegExp {
  return new RegExp(PLACEHOLDER_PATTERN.source, "g");
}

function findAllPlaceholderTokens(text: string): string[] {
  if (!text) return [];
  const re = pattern();
  const out: string[] = [];
  let match: RegExpExecArray | null;
  while ((match = re.exec(text)) !== null) {
    out.push(match[0]);
  }
  return out;
}

/** Unique tokens in a block, for rendering chips without duplicate keys. */
export function findPlaceholderTokens(text: string): string[] {
  return Array.from(new Set(findAllPlaceholderTokens(text)));
}

export function extractPlaceholders(texts: string[]): Placeholder[] {
  const counts = new Map<string, number>();
  for (const text of texts) {
    for (const token of findAllPlaceholderTokens(text)) {
      counts.set(token, (counts.get(token) || 0) + 1);
    }
  }
  return Array.from(counts.entries()).map(([token, count]) => {
    const inner = token.slice(1, -1);
    const separator = inner.indexOf(":");
    const kind = separator >= 0 ? inner.slice(0, separator) : "PLACEHOLDER";
    const label = separator >= 0 ? inner.slice(separator + 1).trim() : inner.trim();
    return { token, kind, label: label || kind, count };
  });
}

export function extractPlaceholdersFromUnits(units: Unit[]): Placeholder[] {
  return extractPlaceholders(units.map((unit) => unit.text));
}

export function unresolvedPlaceholderCount(units: Unit[]): number {
  return extractPlaceholdersFromUnits(units).reduce((sum, item) => sum + item.count, 0);
}

export function hasPlaceholders(text: string): boolean {
  return findAllPlaceholderTokens(text).length > 0;
}

export function replacePlaceholder(text: string, token: string, value: string): string {
  if (!token) return text;
  return text.split(token).join(value);
}

export function applyPlaceholderValue(units: Unit[], token: string, value: string): Unit[] {
  const trimmed = value.trim();
  if (!trimmed) return units;
  return units.map((unit) =>
    unit.text.includes(token) ? { ...unit, text: replacePlaceholder(unit.text, token, trimmed) } : unit,
  );
}

export type TextSegment =
  | { type: "text"; value: string }
  | { type: "placeholder"; value: string };

export function splitPlaceholders(text: string): TextSegment[] {
  const re = pattern();
  const segments: TextSegment[] = [];
  let last = 0;
  let match: RegExpExecArray | null;
  while ((match = re.exec(text)) !== null) {
    if (match.index > last) segments.push({ type: "text", value: text.slice(last, match.index) });
    segments.push({ type: "placeholder", value: match[0] });
    last = match.index + match[0].length;
  }
  if (last < text.length) segments.push({ type: "text", value: text.slice(last) });
  return segments;
}

/** True when the operation still carries placeholder tokens the user must resolve. */
export function operationHasPlaceholders(replacementText: string | null | undefined): boolean {
  return Boolean(replacementText && hasPlaceholders(replacementText));
}
