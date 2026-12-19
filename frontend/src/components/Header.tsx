import React from "react";
import { ThemeToggle } from "./ThemeToggle";

export function Header() {
  return (
    <header className="site-header">
      <div className="container header-inner">
        <div className="brand-block">
          <svg width="24" height="24" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <rect width="24" height="24" rx="4" fill="var(--accent)" />
            <path
              d="M4 13h3.5l2-5 3 8 2-3H20"
              stroke="var(--surface)"
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
          </svg>
          <div className="brand-text">
            <span className="brand-name">TracePulse</span>
            <a
              href="https://chiranth-nandi.vercel.app"
              target="_blank"
              rel="noopener noreferrer"
              className="brand-author"
              aria-label="Chiranth D Nandi portfolio, opens in new tab"
            >
              Chiranth D Nandi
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
        </div>
        <ThemeToggle />
      </div>
    </header>
  );
}
