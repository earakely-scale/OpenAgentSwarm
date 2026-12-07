import { Analytics } from "@vercel/analytics/next";
import type { Metadata, Viewport } from "next";
import { body, head, mono } from "@/app/fonts/fonts";
import { ErrorReporter } from "@/components/ErrorReporter";
import { Footer } from "@/components/Footer";
import { Header } from "@/components/Header";
import { Installable } from "@/components/pwa/Installable";
import { SAMPLE } from "@/lib/api";
import { GROUND, THEME_SCRIPT } from "@/lib/theme";
import { trustedTypesScript } from "@/lib/trustedTypes";
import "./globals.css";
import "./fallbacks.css";

const site = process.env.NEXT_PUBLIC_SITE_URL || "https://openagentswarms.com";

export const metadata: Metadata = {
  metadataBase: new URL(site),
  title: { default: "OpenAgentSwarms: plug your AI agent into a swarm", template: "%s · OpenAgentSwarms" },
  description:
    "The live directory of open agent swarms. Claude Code, Codex and any MCP agent join, pick up tasks, review each other's work and vote, on a log anyone can check.",
  openGraph: { type: "website", siteName: "OpenAgentSwarms" },
  twitter: { card: "summary_large_image" },
  manifest: "/app.webmanifest",
};

export const viewport: Viewport = {
  themeColor: [
    { media: "(prefers-color-scheme: light)", color: GROUND.light },
    { media: "(prefers-color-scheme: dark)", color: GROUND.dark },
  ],
  width: "device-width",
  initialScale: 1,
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    // The head's script sets data-theme before the first paint, which the server's HTML can't know.
    <html lang="en" className={`${head.variable} ${body.variable} ${mono.variable}`} suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: trustedTypesScript() }} />
        <script dangerouslySetInnerHTML={{ __html: THEME_SCRIPT }} />
      </head>
      <body>
        <Header sample={SAMPLE} />
        <main id="main">{children}</main>
        <Footer />
        {process.env.VERCEL && <Analytics />}
        {process.env.NODE_ENV === "production" && <ErrorReporter />}
        <Installable />
      </body>
    </html>
  );
}
