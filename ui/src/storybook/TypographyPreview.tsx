import { useRef, useState, type ReactNode } from "react";
import { Button } from "@gravity-ui/uikit";
import "@fontsource-variable/inter/wght.css";
import "@fontsource-variable/ibm-plex-sans/wght.css";
import "@fontsource-variable/source-sans-3/wght.css";
import "./typographyPreview.css";

const samples = {
  ys: "YS Text",
  inter: "Inter",
  plex: "IBM Plex Sans",
  source: "Source Sans 3",
  system: "Системный",
  base: "Как сейчас",
} as const;
export type FontSample = keyof typeof samples;

export function TypographyPreview({ initial, children }: { initial: FontSample; children: ReactNode }) {
  const [sample, setSample] = useState(initial);
  const preview = useRef<HTMLDivElement>(null);
  function jumpToLooseCards() {
    const heading = preview.current?.querySelector<HTMLButtonElement>('[data-section="unlinked"] .board-section-heading button');
    if (!heading) return;
    if (heading.getAttribute("aria-expanded") === "false") heading.click();
    heading.focus({ preventScroll: true });
    heading.closest("section")?.scrollIntoView({ block: "start" });
  }

  return <div ref={preview} className="type-preview" data-font={sample}>
    <div className="type-toolbar" data-preserve-board-selection>
      <div className="type-samples" role="group" aria-label="Типографика реестра">
        {(Object.keys(samples) as FontSample[]).map(key =>
          <Button key={key} size="m" view="flat" selected={key === sample} aria-pressed={key === sample}
            onClick={() => setSample(key)}>{samples[key]}</Button>)}
      </div>
      <Button size="m" view="outlined" onClick={jumpToLooseCards}>К w/o PRs ↓</Button>
    </div>
    {children}
  </div>;
}
