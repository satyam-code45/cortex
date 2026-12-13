// Citation marker parsing. A marker becomes a chip only if it resolves against
// the run's trace; anything else stays plain text.

import type { Trace, TraceCitation, TraceEvidence } from "./types";

// One piece of an answer: literal markdown text, or a citation chip.
export type AnswerSegment =
  | { kind: "text"; text: string }
  | { kind: "citation"; marker: number; evidence: TraceEvidence };

// A [n] marker, n >= 1 (evidence is numbered from 1).
const markerPattern = /\[([1-9][0-9]*)\]/g;

// parseCitations splits answer markdown into text and chip segments. Unresolved
// markers stay as text; adjacent text segments are merged.
export function parseCitations(
  markdown: string,
  trace: Trace | null,
): AnswerSegment[] {
  const segments: AnswerSegment[] = [];
  let text = "";

  markerPattern.lastIndex = 0;
  let cursor = 0;
  for (const match of markdown.matchAll(markerPattern)) {
    const marker = Number(match[1]);
    const evidence = trace ? resolveMarker(marker, trace) : null;

    text += markdown.slice(cursor, match.index);
    cursor = match.index + match[0].length;

    if (evidence === null) {
      text += match[0];
      continue;
    }
    if (text !== "") {
      segments.push({ kind: "text", text });
      text = "";
    }
    segments.push({ kind: "citation", marker, evidence });
  }
  text += markdown.slice(cursor);
  if (text !== "") {
    segments.push({ kind: "text", text });
  }
  return segments;
}

// rewriteMarkersToLinks rewrites resolvable [n] markers to `[n](#cite-n)` links
// for the renderer to swap for chips. Works on raw markdown, so markers inside
// code spans are rewritten too.
export function rewriteMarkersToLinks(
  markdown: string,
  trace: Trace | null,
): string {
  return parseCitations(markdown, trace)
    .map((s) =>
      s.kind === "text" ? s.text : `[${s.marker}](#cite-${s.marker})`,
    )
    .join("");
}

// resolveMarker maps a marker number to its evidence via the citation rows, or
// null when no citation backs it.
export function resolveMarker(
  marker: number,
  trace: Trace,
): TraceEvidence | null {
  const citation = trace.citations.find((c) => c.marker === `[${marker}]`);
  if (citation) {
    return (
      trace.evidence.find((e) => e.seq === citation.evidence_seq) ??
      evidenceFromCitation(citation)
    );
  }
  return null;
}

// evidenceFromCitation rebuilds evidence from the citation's denormalized copy
// when evidence_seq is missing from the trace.
function evidenceFromCitation(c: TraceCitation): TraceEvidence {
  return {
    id: c.evidence_id,
    seq: c.evidence_seq,
    source: c.source,
    external_id: c.external_id,
    title: c.title,
    url: c.url,
    snippet: c.snippet,
    source_timestamp: c.source_timestamp,
    tool_call_id: null,
  };
}
