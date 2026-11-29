import type { MetadataRoute } from "next";

export const dynamic = "force-static";

export default function manifest(): MetadataRoute.Manifest {
  return {
    name: "NoteToOffer — Resume review & ATS check",
    short_name: "NoteToOffer",
    description:
      "Anonymous ATS resume check, five-seat review, keyword gaps, and an editable rewrite plan.",
    start_url: "/",
    display: "standalone",
    background_color: "#FAF8F5",
    theme_color: "#C2410C",
    icons: [
      { src: "/assets/favicon-32.png", sizes: "32x32", type: "image/png" },
      { src: "/assets/favicon-512.png", sizes: "512x512", type: "image/png" },
    ],
  };
}
