const issueKey = /^[A-Z][A-Z0-9_]*-[1-9][0-9]*$/i;

export function normalizeTicketInput(raw: string): string | undefined {
  const value = raw.trim();
  if (!value) return "";
  if (issueKey.test(value)) {
    return `https://st.yandex-team.ru/${value.toUpperCase()}`;
  }
  if (!/^https?:\/\//i.test(value)) return undefined;
  try {
    const url = new URL(value);
    if (!url.hostname || url.username || url.password) return undefined;
    return url.href;
  } catch { return undefined; }
}

// Keep the grouping key as strict as the daemon's Tracker issue lookup.
export function trackerTicketKey(raw: string): string | undefined {
  let value = raw.trim();
  if (/^https:\/\//i.test(value)) {
    if (!/^https:\/\/st\.yandex-team\.ru\//i.test(value)) return undefined;
    try {
      const url = new URL(value);
      value = decodeURIComponent(url.pathname).replace(/^\//, "").replace(/\/$/, "");
    } catch { return undefined; }
  }
  return issueKey.test(value) ? value.toUpperCase() : undefined;
}

export function ticketLabel(raw: string): string {
  try {
    const url = new URL(raw);
    const segment = url.pathname.split("/").filter(Boolean).at(-1);
    if (!segment) return url.host || "Open ticket";
    try { return decodeURIComponent(segment); } catch { return segment; }
  } catch { return "Open ticket"; }
}
