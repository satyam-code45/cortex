// The frame every non-chat page shares: dot-grid backdrop, a title that rises
// in word by word, an optional line under it and actions on the right.
import Words from "@/components/Words";

export function Page({
  title,
  description,
  actions,
  width = "max-w-5xl",
  children,
}: {
  title: string;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  width?: string;
  children: React.ReactNode;
}) {
  return (
    <div className="paper h-full overflow-y-auto">
      <div className={`mx-auto ${width} px-4 pb-16 pt-10 sm:px-6`}>
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div className="min-w-0">
            <h1 className="text-[28px] leading-tight sm:text-[32px]">
              <Words onLoad text={title} />
            </h1>
            {description && (
              <p className="sb-rise mt-2 max-w-[62ch] text-[15px] leading-relaxed text-muted-foreground" style={{ animationDelay: "250ms" }}>
                {description}
              </p>
            )}
          </div>
          {actions && (
            <div className="sb-fade flex items-center gap-2" style={{ animationDelay: "300ms" }}>
              {actions}
            </div>
          )}
        </header>
        <div className="mt-8">{children}</div>
      </div>
    </div>
  );
}
