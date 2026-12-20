export const DAYS = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"];

// Parse inline `@today`, `@tomorrow`, `@fri`, `@18:00`, `@2026-12-01` and `!high`/`!low`.
export function parseQuickInput(raw, fallbackPrio) {
  let text = raw.trim();
  let priority = fallbackPrio;
  let due = null;

  text = text.replace(/(?:^|\s)!(high|med|medium|low)\b/gi, (_, p) => {
    const k = p.toLowerCase();
    priority = k === "med" ? "medium" : k;
    return "";
  });

  const now = new Date();
  let targetDate = null;
  let explicitTime = null;

  text = text.replace(/(?:^|\s)@(today|tomorrow|sun|mon|tue|wed|thu|fri|sat|\d{4}-\d{2}-\d{2})\b/gi, (_, tok) => {
    const low = tok.toLowerCase();
    const d = new Date(now.getFullYear(), now.getMonth(), now.getDate(), 18, 0, 0, 0);
    if (low === "today") {
      targetDate = d;
    } else if (low === "tomorrow") {
      d.setDate(d.getDate() + 1);
      targetDate = d;
    } else if (/^\d{4}-\d{2}-\d{2}$/.test(low)) {
      const [y, m, day] = low.split("-").map(Number);
      targetDate = new Date(y, m - 1, day, 18, 0, 0, 0);
    } else {
      const want = DAYS.indexOf(low);
      if (want >= 0) {
        let diff = (want - d.getDay() + 7) % 7;
        if (diff === 0) diff = 7;
        d.setDate(d.getDate() + diff);
        targetDate = d;
      }
    }
    return "";
  });

  text = text.replace(/(?:^|\s)@?(\d{1,2}):(\d{2})\b/g, (m, hh, mm) => {
    const h = Number(hh);
    const min = Number(mm);
    if (h >= 0 && h <= 23 && min >= 0 && min <= 59) {
      explicitTime = [h, min];
      return "";
    }
    return m;
  });

  if (targetDate || explicitTime) {
    const d = targetDate ?? new Date(now.getFullYear(), now.getMonth(), now.getDate(), 18, 0, 0, 0);
    if (explicitTime) d.setHours(explicitTime[0], explicitTime[1], 0, 0);
    due = d.getTime();
  }

  return { text: text.replace(/\s+/g, " ").trim(), priority, due };
}
