import type { Metadata } from "next";
import "./globals.css";

export const metadata: Metadata = {
  title: "TracePulse: Adaptive Tail-Sampling & Critical-Path RCA",
  description:
    "Go 1.24 zero-alloc OTLP ingestor, two-tier adaptive tail sampling, DAG critical-path RCA, GenAI span analytics, and ClickHouse OSS.",
  icons: {
    icon: "/favicon.svg",
  },
  openGraph: {
    title: "TracePulse: Adaptive OpenTelemetry tail-sampling and critical-path RCA.",
    description:
      "111/111 root causes found · 94.4% storage saved · zero-alloc Go OTLP engine.",
    images: [{ url: "/og.svg", width: 1200, height: 630 }],
  },
};

export default function RootLayout({
  children,
}: Readonly<{
  children: React.ReactNode;
}>) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head>
        <meta name="color-scheme" content="light dark" />
        <link rel="preconnect" href="https://fonts.googleapis.com" />
        <link rel="preconnect" href="https://fonts.gstatic.com" crossOrigin="anonymous" />
        <link
          href="https://fonts.googleapis.com/css2?family=Inter:wght@400;500;600;700&family=Source+Serif+4:wght@600;700&display=swap"
          rel="stylesheet"
        />
        <script
          dangerouslySetInnerHTML={{
            __html: `
              (function() {
                try {
                  var saved = localStorage.getItem('tp-theme');
                  var prefersDark = window.matchMedia('(prefers-color-scheme: dark)').matches;
                  if (saved === 'dark' || (!saved && prefersDark)) {
                    document.documentElement.setAttribute('data-theme', 'dark');
                  } else {
                    document.documentElement.setAttribute('data-theme', 'light');
                  }
                } catch (e) {}
              })();
            `,
          }}
        />
      </head>
      <body>{children}</body>
    </html>
  );
}
