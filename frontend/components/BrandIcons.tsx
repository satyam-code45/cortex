// Jira, Notion and Gmail marks for places that name a source. Jira and Notion
// are Simple Icons paths; Gmail is its official multicolour mark. `color` is
// the source's signal colour (dots, underlines), separate from the drawing.
export const BRAND = {
  jira: {
    color: "#2684FF",
    viewBox: "0 0 24 24",
    d: "M11.571 11.513H0a5.218 5.218 0 0 0 5.232 5.215h2.13v2.057A5.215 5.215 0 0 0 12.575 24V12.518a1.005 1.005 0 0 0-1.005-1.005zm5.723-5.756H5.736a5.215 5.215 0 0 0 5.215 5.214h2.129v2.058a5.218 5.218 0 0 0 5.215 5.214V6.758a1.001 1.001 0 0 0-1.001-1.001zM23.013 0H11.455a5.215 5.215 0 0 0 5.215 5.215h2.129v2.057A5.215 5.215 0 0 0 24 12.483V1.005A1.001 1.001 0 0 0 23.013 0Z",
  },
  notion: {
    color: "var(--foreground)",
    viewBox: "0 0 24 24",
    d: "M4.459 4.208c.746.606 1.026.56 2.428.466l13.215-.793c.28 0 .047-.28-.046-.326L17.86 1.968c-.42-.326-.981-.7-2.055-.607L3.01 2.295c-.466.046-.56.28-.374.466zm.793 3.08v13.904c0 .747.373 1.027 1.214.98l14.523-.84c.841-.046.935-.56.935-1.167V6.354c0-.606-.233-.933-.748-.887l-15.177.887c-.56.047-.747.327-.747.933zm14.337.745c.093.42 0 .84-.42.888l-.7.14v10.264c-.608.327-1.168.514-1.635.514-.748 0-.935-.234-1.495-.933l-4.577-7.186v6.952L12.21 19s0 .84-1.168.84l-3.222.186c-.093-.186 0-.653.327-.746l.84-.233V9.854L7.822 9.76c-.094-.42.14-1.026.793-1.073l3.456-.233 4.764 7.279v-6.44l-1.215-.139c-.093-.514.28-.887.747-.933zM1.936 1.035l13.31-.98c1.634-.14 2.055-.047 3.082.7l4.249 2.986c.7.513.934.653.934 1.213v16.378c0 1.026-.373 1.634-1.68 1.726l-15.458.934c-.98.047-1.448-.093-1.962-.747l-3.129-4.06c-.56-.747-.793-1.306-.793-1.96V2.667c0-.839.374-1.54 1.447-1.632z",
  },
  gmail: {
    // The official four-colour mark, from Wikimedia Commons "Gmail icon (2020).svg".
    color: "#EA4335",
    viewBox: "52 42 88 66",
    paths: [
      { fill: "#4285f4", d: "M58 108h14V74L52 59v43c0 3.32 2.69 6 6 6" },
      { fill: "#34a853", d: "M120 108h14c3.32 0 6-2.69 6-6V59l-20 15" },
      { fill: "#fbbc04", d: "M120 48v26l20-15v-8c0-7.42-8.47-11.65-14.4-7.2" },
      { fill: "#ea4335", d: "M72 74V48l24 18 24-18v26L96 92" },
      { fill: "#c5221f", d: "M52 51v8l20 15V48l-5.6-4.2c-5.94-4.45-14.4-.22-14.4 7.2" },
    ],
  },
} as const;

export type Brand = keyof typeof BRAND;

// The mark's paths, for use inside another <svg> or on their own.
export function BrandPaths({ name }: { name: Brand }) {
  const b = BRAND[name];
  if ("paths" in b) return <>{b.paths.map((p) => <path key={p.d} d={p.d} fill={p.fill} />)}</>;
  return <path d={b.d} fill={b.color} />;
}

export function BrandIcon({ name, className = "size-4" }: { name: Brand; className?: string }) {
  return (
    <svg viewBox={BRAND[name].viewBox} className={className} aria-hidden="true">
      <BrandPaths name={name} />
    </svg>
  );
}
