import React from "react";
import { ThemeToggle } from "./ThemeToggle";

export function Header() {
  return (
    <header className="site-header">
      <div className="container header-inner">
        <div className="header-left">
          <h1 className="site-title">OpenTelemetry Tail Sampler and Root-Cause Analysis</h1>
          <a
            href="https://chiranth-nandi.vercel.app"
            target="_blank"
            rel="noopener noreferrer"
            className="site-byline"
            aria-label="Chiranth D Nandi portfolio, opens in new tab"
          >
            by Chiranth D Nandi (B.Tech CSE(AI&amp;ML&apos;2028))
            <svg width="11" height="11" viewBox="0 0 16 16" fill="none" aria-hidden="true">
              <path
                d="M4.5 11.5L11.5 4.5M11.5 4.5H6M11.5 4.5V10"
                stroke="currentColor"
                strokeWidth="1.5"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
            </svg>
          </a>
        </div>
        <ThemeToggle />
      </div>
    </header>
  );
}
