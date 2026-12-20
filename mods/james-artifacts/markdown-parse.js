// Parse Markdown into structured blocks for clean GPUI rendering.
export function parseMarkdownBlocks(md) {
  const lines = String(md || "").replace(/\r\n/g, "\n").split("\n");
  const blocks = [];
  let i = 0;

  while (i < lines.length) {
    const line = lines[i];
    const trimmed = line.trim();

    if (!trimmed) {
      i++;
      continue;
    }

    // Fenced code or Mermaid block
    if (trimmed.startsWith("```")) {
      const lang = trimmed.slice(3).trim().toLowerCase();
      const codeLines = [];
      i++;
      while (i < lines.length && !lines[i].trim().startsWith("```")) {
        codeLines.push(lines[i]);
        i++;
      }
      if (i < lines.length) i++;
      blocks.push({
        type: lang === "mermaid" ? "mermaid" : "code",
        lang: lang || "text",
        text: codeLines.join("\n"),
      });
      continue;
    }

    // Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      blocks.push({ type: "hr" });
      i++;
      continue;
    }

    // Headings
    const hMatch = /^(#{1,4})\s+(.*)$/.exec(trimmed);
    if (hMatch) {
      blocks.push({ type: "heading", level: hMatch[1].length, text: hMatch[2].trim() });
      i++;
      continue;
    }

    // GitHub Alert / Blockquote
    if (trimmed.startsWith(">")) {
      const quoteLines = [];
      while (i < lines.length && lines[i].trim().startsWith(">")) {
        quoteLines.push(lines[i].trim().replace(/^>\s?/, ""));
        i++;
      }
      const first = quoteLines[0] || "";
      const alertMatch = /^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$/i.exec(first);
      if (alertMatch) {
        const body = [alertMatch[2], ...quoteLines.slice(1)].filter(Boolean).join("\n");
        blocks.push({ type: "alert", kind: alertMatch[1].toUpperCase(), text: body });
      } else {
        blocks.push({ type: "quote", text: quoteLines.join("\n") });
      }
      continue;
    }

    // Checklist item
    const checkMatch = /^[-*]\s+\[([ xX])\]\s+(.*)$/.exec(trimmed);
    if (checkMatch) {
      blocks.push({
        type: "check",
        checked: checkMatch[1].toLowerCase() === "x",
        text: checkMatch[2].trim(),
      });
      i++;
      continue;
    }

    // Bullet or numbered list item
    const listMatch = /^([-*]|\d+\.)\s+(.*)$/.exec(trimmed);
    if (listMatch) {
      blocks.push({ type: "list", marker: listMatch[1], text: listMatch[2].trim() });
      i++;
      continue;
    }

    // Paragraph (collect consecutive plain lines)
    const para = [trimmed];
    i++;
    while (i < lines.length) {
      const next = lines[i].trim();
      if (
        !next ||
        next.startsWith("```") ||
        next.startsWith("#") ||
        next.startsWith(">") ||
        /^[-*]\s+/.test(next) ||
        /^\d+\.\s+/.test(next) ||
        /^(-{3,}|\*{3,}|_{3,})$/.test(next)
      ) {
        break;
      }
      para.push(next);
      i++;
    }
    blocks.push({ type: "paragraph", text: para.join(" ") });
  }
  return blocks;
}

// Clean inline markdown syntax for readable GPUI text.
export function cleanInline(s) {
  return String(s || "")
    .replace(/\[([^\]]+)\]\([^)]+\)/g, "$1")
    .replace(/\*\*([^*]+)\*\*/g, "$1")
    .replace(/__([^_]+)__/g, "$1")
    .replace(/`([^`]+)`/g, "$1");
}
