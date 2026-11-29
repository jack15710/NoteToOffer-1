import type { Unit } from "./types";

function normalize(value: string): string {
  return value
    .toLowerCase()
    .replace(/[^a-z0-9+#./]+/g, " ")
    .replace(/\s+/g, " ")
    .trim();
}

function hasBoundary(text: string, term: string): boolean {
  const padded = ` ${text} `;
  const target = ` ${term} `;
  if (padded.includes(target)) return true;
  // A term ending in punctuation (. / + #) is often followed by a space, which
  // the padding above already handles. Fall back to a token scan for the rest.
  const tokens = new Set(text.split(" "));
  return tokens.has(term);
}

/** Accept strings, arrays, and the object shapes used by P1 keyword plans. */
export function toTermList(value: unknown): string[] {
  const out: string[] = [];
  const visit = (item: unknown) => {
    if (typeof item === "string") {
      const trimmed = item.trim();
      if (!trimmed) return;
      if (/[,;\n]/.test(trimmed) && trimmed.length < 240) {
        for (const part of trimmed.split(/[,;\n]/)) visit(part);
      } else {
        out.push(trimmed);
      }
      return;
    }
    if (Array.isArray(item)) {
      item.forEach(visit);
      return;
    }
    if (item && typeof item === "object") {
      const record = item as Record<string, unknown>;
      for (const key of ["term", "text", "keyword", "canonical_term", "label", "value", "name"]) {
        if (typeof record[key] === "string") {
          visit(record[key]);
          return;
        }
      }
    }
  };
  visit(value);
  return uniqueTerms(out);
}

export function uniqueTerms(terms: string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const term of terms) {
    const trimmed = term.trim();
    if (!trimmed) continue;
    const key = normalize(trimmed);
    if (!key || seen.has(key)) continue;
    seen.add(key);
    out.push(trimmed);
  }
  return out;
}

export function termPresent(term: string, text: string): boolean {
  const normalizedTerm = normalize(term);
  if (!normalizedTerm) return false;
  const normalizedText = normalize(text);
  if (!normalizedText) return false;
  return hasBoundary(normalizedText, normalizedTerm);
}

export interface KeywordCoverage {
  total: number;
  found: string[];
  missing: string[];
  ratio: number;
}

export function keywordCoverage(units: Unit[], terms: string[]): KeywordCoverage {
  const unique = uniqueTerms(terms);
  const text = units.map((unit) => unit.text).join("\n");
  const found: string[] = [];
  const missing: string[] = [];
  for (const term of unique) {
    if (termPresent(term, text)) found.push(term);
    else missing.push(term);
  }
  return {
    total: unique.length,
    found,
    missing,
    ratio: unique.length ? found.length / unique.length : 0,
  };
}

export { normalize as normalizeKeywords };
