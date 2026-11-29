/**
 * Client-side image normalisation for promo screenshots.
 *
 * The API ingress currently rejects multipart bodies above 60 KB, so the Web
 * client budgets the *whole claim* (all screenshots + multipart overhead) under
 * 60 KB. One screenshot gets the full budget; adding more re-compresses all
 * originals so the total stays below the limit.
 */
export const MAX_PROMO_IMAGE_BYTES = 10 * 1024 * 1024;
export const MAX_PROMO_IMAGES = 6;
/** File-byte budget; leaves ~2 KB for multipart headers/fields under the 60 KB cap. */
export const MAX_PROMO_TOTAL_BYTES = 56 * 1024;

export async function compressImageFile(
  file: File,
  options: { maxEdge?: number; quality?: number; maxBytes?: number } = {},
): Promise<File> {
  const maxEdge = options.maxEdge ?? 1600;
  const maxBytes = options.maxBytes ?? MAX_PROMO_TOTAL_BYTES;

  if (!file.type.startsWith("image/")) {
    throw new Error("Only image files can be uploaded.");
  }
  if (file.size > MAX_PROMO_IMAGE_BYTES) {
    throw new Error("Each screenshot must be 10 MB or smaller.");
  }

  const bitmap = await loadBitmap(file);
  try {
    let scale = Math.min(1, maxEdge / Math.max(bitmap.width, bitmap.height));
    let width = Math.max(1, Math.round(bitmap.width * scale));
    let height = Math.max(1, Math.round(bitmap.height * scale));
    let quality = options.quality ?? 0.75;

    for (let attempt = 0; attempt < 16; attempt += 1) {
      const canvas = document.createElement("canvas");
      canvas.width = width;
      canvas.height = height;
      const context = canvas.getContext("2d");
      if (!context) throw new Error("This browser cannot process the image.");
      context.drawImage(bitmap.source, 0, 0, width, height);

      const blob = await new Promise<Blob>((resolve, reject) => {
        canvas.toBlob(
          (result) => (result ? resolve(result) : reject(new Error("Image compression failed."))),
          "image/jpeg",
          quality,
        );
      });
      if (blob.size <= maxBytes) {
        const base = file.name.replace(/\.[^.]+$/, "") || "screenshot";
        return new File([blob], `${base}.jpg`, {
          type: "image/jpeg",
          lastModified: Date.now(),
        });
      }

      if (quality > 0.35) {
        quality = Math.max(0.35, quality - 0.1);
      } else {
        width = Math.max(1, Math.round(width * 0.85));
        height = Math.max(1, Math.round(height * 0.85));
        quality = 0.65;
      }
    }

    throw new Error(
      "This screenshot is too detailed to fit within the 60 KB total limit. Crop it or use fewer images.",
    );
  } finally {
    bitmap.close();
  }
}

async function loadBitmap(file: File): Promise<{ source: CanvasImageSource; width: number; height: number; close: () => void }> {
  if (typeof createImageBitmap === "function") {
    try {
      const bitmap = await createImageBitmap(file);
      return {
        source: bitmap,
        width: bitmap.width,
        height: bitmap.height,
        close: () => bitmap.close(),
      };
    } catch {
      // Fall back to an HTMLImageElement below (some HEIC/SVG cases).
    }
  }

  const objectUrl = URL.createObjectURL(file);
  try {
    const image = await new Promise<HTMLImageElement>((resolve, reject) => {
      const element = new Image();
      element.onload = () => resolve(element);
      element.onerror = () => reject(new Error("This image could not be read."));
      element.src = objectUrl;
    });
    return {
      source: image,
      width: image.naturalWidth,
      height: image.naturalHeight,
      close: () => URL.revokeObjectURL(objectUrl),
    };
  } catch (error) {
    URL.revokeObjectURL(objectUrl);
    throw error;
  }
}
