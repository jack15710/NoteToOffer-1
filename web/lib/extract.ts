export const MAX_RESUME_FILE_BYTES = 5 * 1024 * 1024;

export class ResumeFileError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ResumeFileError";
  }
}

export interface ExtractedResume {
  text: string;
  fileName: string;
  pages?: number;
  kind: "pdf" | "docx" | "text";
  warnings: string[];
}

function extensionOf(name: string): string {
  const index = name.lastIndexOf(".");
  return index >= 0 ? name.slice(index).toLowerCase() : "";
}

function normalizeExtractedText(text: string): string {
  return text
    .replace(/\u0000/g, "")
    .replace(/\r\n?/g, "\n")
    .replace(/[ \t]+\n/g, "\n")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

interface PdfTextItem {
  str?: string;
  transform?: number[];
  width?: number;
  height?: number;
}

interface PdfLine {
  y: number;
  items: Array<{ x: number; width: number; str: string }>;
}

const BULLET_GLYPH = /^([•·▪◦‣∙●○◆◇\-–—*])\s*/;

/**
 * Reconstruct lines from PDF text items using their coordinates. This is more
 * reliable than trusting hasEOL, and it lets us recover list indentation:
 * many PDFs draw bullet markers as vector glyphs, so the marker itself is not
 * in the text layer. An indented, capitalized line is normalised to "- …" so
 * the rule-based structure check can see the bullet structure.
 */
async function extractPdf(file: File): Promise<{ text: string; pages: number }> {
  const pdfjs = await import("pdfjs-dist");
  pdfjs.GlobalWorkerOptions.workerSrc = "/pdf.worker.min.mjs";

  const data = new Uint8Array(await file.arrayBuffer());
  let document: Awaited<ReturnType<typeof pdfjs.getDocument>["promise"]> | null = null;
  try {
    const loadingTask = pdfjs.getDocument({
      data,
      isEvalSupported: false,
      useSystemFonts: true,
    });
    document = await loadingTask.promise;
    const pageTexts: string[] = [];
    const allLines: PdfLine[] = [];

    for (let pageNumber = 1; pageNumber <= document.numPages; pageNumber += 1) {
      const page = await document.getPage(pageNumber);
      const content = await page.getTextContent();
      const lines: PdfLine[] = [];

      for (const rawItem of content.items) {
        const item = rawItem as PdfTextItem;
        const str = item.str ?? "";
        if (!str.trim()) continue;
        const transform = item.transform || [1, 0, 0, 1, 0, 0];
        const x = transform[4] ?? 0;
        const y = transform[5] ?? 0;
        const width = item.width ?? 0;
        let line = lines.find((candidate) => Math.abs(candidate.y - y) <= 3);
        if (!line) {
          line = { y, items: [] };
          lines.push(line);
        }
        line.items.push({ x, width, str });
      }

      lines.sort((a, b) => b.y - a.y);
      for (const line of lines) {
        line.items.sort((a, b) => a.x - b.x);
        allLines.push(line);
      }
      page.cleanup();
    }

    if (!allLines.length) {
      return { text: "", pages: document.numPages };
    }

    const margin = Math.min(
      ...allLines
        .filter((line) => line.items.length)
        .map((line) => line.items[0].x),
    );

    const output: string[] = [];
    for (const line of allLines) {
      let text = "";
      let previousEnd = -1;
      for (const item of line.items) {
        if (text && item.x - previousEnd > 2) text += " ";
        text += item.str;
        previousEnd = item.x + item.width;
      }
      text = text.replace(/\s+/g, " ").trim();
      if (!text) continue;

      const indent = line.items[0].x - margin;
      const indented = indent > 8 && indent < 100;
      if (BULLET_GLYPH.test(text)) {
        output.push(`- ${text.replace(BULLET_GLYPH, "")}`);
        continue;
      }
      if (indented) {
        const previous = output[output.length - 1];
        if (/^[a-z]/.test(text) && previous?.startsWith("- ")) {
          output[output.length - 1] = `${previous} ${text}`;
        } else if (/^[A-Z0-9]/.test(text)) {
          output.push(`- ${text}`);
        } else {
          output.push(text);
        }
        continue;
      }
      output.push(text);
    }

    return {
      text: normalizeExtractedText(output.join("\n")),
      pages: document.numPages,
    };
  } catch (error) {
    const name = error instanceof Error ? error.name : "";
    if (name === "PasswordException") {
      throw new ResumeFileError("This PDF is password-protected. Remove the password and try again.");
    }
    if (name === "InvalidPDFException") {
      throw new ResumeFileError("This file doesn't look like a valid PDF. Try another copy.");
    }
    throw new ResumeFileError("We couldn't read text from this PDF. Paste the text instead.");
  } finally {
    if (document) {
      try {
        await document.destroy();
      } catch {
        // ignore
      }
    }
  }
}

async function extractDocx(file: File): Promise<string> {
  try {
    const mammoth = await import("mammoth");
    const result = await mammoth.convertToHtml({ arrayBuffer: await file.arrayBuffer() });
    if (typeof DOMParser === "undefined") {
      return normalizeExtractedText(result.value || "");
    }
    const document = new DOMParser().parseFromString(result.value || "", "text/html");
    const blocks = document.body.querySelectorAll("p, li, h1, h2, h3, h4, h5, h6");
    const lines: string[] = [];
    for (const block of Array.from(blocks)) {
      // A paragraph inside a list item would duplicate the li's text.
      if (block.tagName !== "LI" && block.closest("li")) continue;
      const text = (block.textContent || "").replace(/\s+/g, " ").trim();
      if (!text) continue;
      if (block.tagName === "LI") lines.push(`- ${text}`);
      else if (/^H[1-6]$/.test(block.tagName)) lines.push(text.toUpperCase());
      else lines.push(text);
    }
    if (lines.length) return normalizeExtractedText(lines.join("\n"));
    return normalizeExtractedText(result.value || "");
  } catch {
    throw new ResumeFileError("We couldn't read this DOCX. Save it as a new .docx and try again.");
  }
}

/**
 * Extract resume text entirely in the browser. Files are never uploaded:
 * only the resulting text is sent to the API.
 */
export async function extractResumeFile(file: File): Promise<ExtractedResume> {
  if (file.size > MAX_RESUME_FILE_BYTES) {
    throw new ResumeFileError("Files must be 5 MB or smaller.");
  }

  const extension = extensionOf(file.name);
  const isPdf = extension === ".pdf" || file.type === "application/pdf";
  const isDocx =
    extension === ".docx" ||
    file.type === "application/vnd.openxmlformats-officedocument.wordprocessingml.document";
  const isText = extension === ".txt" || extension === ".md" || file.type.startsWith("text/");

  if (!isPdf && !isDocx && !isText) {
    throw new ResumeFileError("Upload a PDF, DOCX, TXT, or MD file.");
  }

  let text = "";
  let pages: number | undefined;
  const warnings: string[] = [];

  if (isPdf) {
    const result = await extractPdf(file);
    text = result.text;
    pages = result.pages;
    if (!text || text.replace(/\s/g, "").length < 40) {
      throw new ResumeFileError(
        "No selectable text found in this PDF. It may be a scan — paste the text instead.",
      );
    }
  } else if (isDocx) {
    text = await extractDocx(file);
  } else {
    text = normalizeExtractedText(await file.text());
  }

  if (!text) {
    throw new ResumeFileError("We couldn't find any text in this file. Paste it instead.");
  }
  if (text.length > 120_000) {
    text = text.slice(0, 120_000);
    warnings.push("Only the first 120,000 characters were kept.");
  }

  return {
    text,
    fileName: file.name,
    pages,
    kind: isPdf ? "pdf" : isDocx ? "docx" : "text",
    warnings,
  };
}

export function formatFileSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`;
}
