import type { Config } from "tailwindcss";

/**
 * Design tokens mirror the iOS theme (warm paper + coral) and the brand's
 * web marketing palette. Primary accent is #C2410C (AA on white at 6.4:1).
 */
const config: Config = {
  content: [
    "./app/**/*.{ts,tsx}",
    "./components/**/*.{ts,tsx}",
    "./lib/**/*.{ts,tsx}",
  ],
  theme: {
    extend: {
      colors: {
        paper: {
          DEFAULT: "#FAF8F5",
          card: "#FFFFFF",
          sunk: "#F3EEE7",
          deep: "#EDE5DA",
        },
        ink: {
          DEFAULT: "#1C1917",
          mid: "#57534E",
          low: "#6B645E",
          faint: "#6F6860",
        },
        line: {
          DEFAULT: "#E7E1D9",
          strong: "#D8CFC4",
        },
        accent: {
          DEFAULT: "#C2410C",
          fill: "#E85D2A",
          soft: "#FDF0E9",
          wash: "#FBE4D8",
          ink: "#9A3412",
        },
        success: {
          DEFAULT: "#116932",
          soft: "#E8F5EC",
        },
        warning: {
          DEFAULT: "#854D0E",
          soft: "#FBF3DC",
        },
        danger: {
          DEFAULT: "#B42318",
          soft: "#FDECEA",
        },
        info: {
          DEFAULT: "#1D4ED8",
          soft: "#EAF0FE",
        },
      },
      fontFamily: {
        sans: [
          "-apple-system",
          "BlinkMacSystemFont",
          "Segoe UI",
          "Helvetica Neue",
          "Arial",
          "PingFang SC",
          "Hiragino Sans GB",
          "Microsoft YaHei",
          "sans-serif",
        ],
        serif: [
          "Iowan Old Style",
          "Palatino Linotype",
          "Palatino",
          "Book Antiqua",
          "Georgia",
          "Times New Roman",
          "serif",
        ],
        mono: [
          "ui-monospace",
          "SFMono-Regular",
          "SF Mono",
          "Menlo",
          "Consolas",
          "Liberation Mono",
          "monospace",
        ],
      },
      fontSize: {
        "2xs": ["0.6875rem", { lineHeight: "1rem" }],
      },
      borderRadius: {
        card: "18px",
        hero: "22px",
        tile: "12px",
      },
      boxShadow: {
        card: "0 1px 2px rgba(28,25,23,0.04), 0 8px 24px -12px rgba(28,25,23,0.14)",
        lift: "0 2px 4px rgba(28,25,23,0.05), 0 18px 48px -20px rgba(28,25,23,0.22)",
        ring: "0 0 0 1px rgba(28,25,23,0.06)",
      },
      maxWidth: {
        page: "1200px",
        prose: "68ch",
      },
      keyframes: {
        "fade-up": {
          "0%": { opacity: "0", transform: "translateY(10px)" },
          "100%": { opacity: "1", transform: "translateY(0)" },
        },
        "pulse-soft": {
          "0%, 100%": { opacity: "1" },
          "50%": { opacity: "0.55" },
        },
        "spin-slow": {
          to: { transform: "rotate(360deg)" },
        },
      },
      animation: {
        "fade-up": "fade-up 420ms cubic-bezier(0.22,0.68,0.22,1) both",
        "pulse-soft": "pulse-soft 1.8s ease-in-out infinite",
        "spin-slow": "spin-slow 1.1s linear infinite",
      },
    },
  },
  plugins: [],
};

export default config;
