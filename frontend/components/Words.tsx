import { Fragment } from "react";

// Two heading motions (the third, a rotating word, is RotatingWord.tsx):
// - "rise": the whole heading lifts out of one mask in a single motion. For
//   section headings (on scroll) and page titles (onLoad). Calm and quick.
// - "assemble": every letter comes into focus at its own moment, in a scattered
//   order. Only for the one big first-impression heading on a page.
// `marks` underlines chosen words in a colour, grown from the centre.
// The scatter is a fixed hash of the index, so server and client agree.
const scatter = (i: number) => {
  const x = Math.sin(i * 12.9898 + 4.1414) * 43758.5453;
  return x - Math.floor(x);
};

export default function Words({
  text,
  onLoad = false,
  variant = "rise",
  marks,
}: {
  text: string;
  onLoad?: boolean;
  variant?: "rise" | "assemble";
  marks?: Record<string, string>;
}) {
  const assemble = variant === "assemble";
  let c = 0;
  const letters = (s: string) =>
    assemble
      ? [...s].map((ch) => (
          <span key={c} className="cx-ch" style={{ "--r": scatter(c++) } as React.CSSProperties}>
            {ch}
          </span>
        ))
      : s;

  const words = text.split(" ").map((w, i) => {
    const bare = w.replace(/[^\w]/g, "");
    const mark = marks?.[bare];
    const body = mark ? (
      <>
        <span className="cx-mark" style={{ "--mark": mark } as React.CSSProperties}>{letters(bare)}</span>
        {letters(w.slice(bare.length))}
      </>
    ) : (
      letters(w)
    );
    return (
      <Fragment key={i}>
        {assemble ? <span className="cx-word">{body}</span> : body}{" "}
      </Fragment>
    );
  });

  if (assemble) return <span className={onLoad ? "cx-assemble cx-now" : "cx-assemble"}>{words}</span>;
  return (
    <span className={onLoad ? "cx-rise cx-now" : "cx-rise sb-words"}>
      <span>{words}</span>
    </span>
  );
}
