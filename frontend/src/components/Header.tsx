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
            <svg width="13" height="13" viewBox="0 0 24 24" fill="none" aria-hidden="true">
              <path
                d="M14 5h5v5M19 5l-9 9"
                stroke="currentColor"
                strokeWidth="1.8"
                strokeLinecap="round"
                strokeLinejoin="round"
              />
              <path
                d="M19 13v5a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V7a2 2 0 0 1 2-2h5"
                stroke="currentColor"
                strokeWidth="1.8"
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
