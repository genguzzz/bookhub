// Loading skeletons. Each one is built from the same classes as the component it stands for (.bgrid/.bcard,
// .lrow, .hero, .task, .sitem, .setrow …), so the grid, sizes and spacing are the real ones and nothing moves when
// the data arrives. Text placeholders sit inside the real text element (`Text`), so a line is exactly as tall as the
// text it stands for. One shimmer (.sk, styles.css) for both themes.
import type { CSSProperties, ReactNode } from "react";

const range = (n: number) => Array.from({ length: n }, (_, i) => i);

/** A block (cover, button, avatar …). */
export function Block({ w, h, r, className, style }: { w?: number | string; h?: number | string; r?: number | string; className?: string; style?: CSSProperties }) {
  return <div className={`sk${className ? ` ${className}` : ""}`} style={{ width: w, height: h, borderRadius: r, ...style }} aria-hidden />;
}

/** A line of text inside an element that has the real text class: as tall as that element's line. */
export function Text({ w = "70%" }: { w?: number | string }) {
  return <span className="sk sk-t" style={{ width: w }} aria-hidden />;
}

/** The placeholder of a .cover (same aspect ratio and radius). */
export function CoverBlock({ className }: { className?: string }) {
  return <div className={`cover sk${className ? ` ${className}` : ""}`} aria-hidden />;
}

/** Skeleton region: hidden from assistive tech, labelled once. */
function Busy({ children, className, style }: { children: ReactNode; className?: string; style?: CSSProperties }) {
  return (
    <div className={className} style={style} aria-busy="true" aria-label="正在加载">
      {children}
    </div>
  );
}

/** Stacked bars for small lists whose rows are plain blocks of a known height (AI panel, share links). */
export function Bars({ n = 3, h = 48, gap = 8, r = 12 }: { n?: number; h?: number; gap?: number; r?: number }) {
  return (
    <Busy style={{ display: "flex", flexDirection: "column", gap }}>
      {range(n).map((i) => <Block key={i} h={h} r={r} />)}
    </Busy>
  );
}

// ---------- covers ----------
export function BookCardSkeleton({ i = 0 }: { i?: number }) {
  return (
    <div className="bcard sk-card">
      <CoverBlock />
      <div className="t"><Text w={i % 3 === 1 ? "62%" : "86%"} /></div>
      <div className="a"><Text w={i % 2 ? "40%" : "55%"} /></div>
    </div>
  );
}

/** Same grid as the loaded .bgrid. */
export function BookGridSkeleton({ n = 12 }: { n?: number }) {
  return (
    <Busy className="bgrid">
      {range(n).map((i) => <BookCardSkeleton key={i} i={i} />)}
    </Busy>
  );
}

/** A horizontal shelf (.hrow). */
export function ShelfSkeleton({ n = 8 }: { n?: number }) {
  return (
    <Busy className="hrow" style={{ overflow: "hidden" }}>
      {range(n).map((i) => <BookCardSkeleton key={i} i={i} />)}
    </Busy>
  );
}

/** A section heading (.section-h h2). */
export function SectionHeadSkeleton({ w = 96 }: { w?: number }) {
  return (
    <div className="section-h">
      <h2><Text w={w} /></h2>
    </div>
  );
}

// ---------- rows ----------
/** List rows (.lrow) in a .list card: a small cover (books) or a round icon (libraries) and two lines. */
export function RowsSkeleton({ n = 6, lead = "cover", meta = true }: { n?: number; lead?: "cover" | "icon"; meta?: boolean }) {
  return (
    <Busy className="list card" style={{ padding: 6 }}>
      {range(n).map((i) => (
        <div key={i} className="lrow">
          {lead === "cover" ? <CoverBlock /> : <Block className="ibtn" r={11} />}
          <div className="grow">
            <div className="t"><Text w={i % 2 ? "38%" : "52%"} /></div>
            <div className="s"><Text w={i % 2 ? "24%" : "30%"} /></div>
          </div>
          {meta ? <div className="meta"><Text w={36} /></div> : null}
        </div>
      ))}
    </Busy>
  );
}

/** Settings rows (.setrow): icon, bold line and small line, optional trailing control. */
export function SetRowsSkeleton({ n = 3, icon = true, control }: { n?: number; icon?: boolean; control?: "toggle" | "buttons" }) {
  return (
    <Busy>
      {range(n).map((i) => (
        <div key={i} className="setrow">
          {icon ? <Block w={20} h={20} r={6} /> : null}
          <div className="grow">
            <b><Text w={i % 2 ? "30%" : "42%"} /></b>
            <small><Text w={i % 2 ? "55%" : "68%"} /></small>
          </div>
          {control === "toggle" ? <Block w={46} h={28} r={14} /> : control === "buttons" ? <Block w={150} h={32} r={9} /> : null}
        </div>
      ))}
    </Busy>
  );
}

/** A key/value list (.kv). */
export function KvSkeleton({ n = 5 }: { n?: number }) {
  return (
    <Busy>
      <dl className="kv">
        {range(n).map((i) => (
          <div key={i} style={{ display: "contents" }}>
            <dt><Text w="60%" /></dt>
            <dd><Text w={i % 2 ? "30%" : "45%"} /></dd>
          </div>
        ))}
      </dl>
    </Busy>
  );
}

// ---------- detail ----------
/** The detail page hero (.hero): cover, title, people, chips, the big action buttons, description. */
export function HeroSkeleton({ back = true, actions = 3 }: { back?: boolean; actions?: number }) {
  return (
    <Busy>
      {back ? <div className="back"><Text w={44} /></div> : null}
      <div className="hero" style={{ marginTop: 12 }}>
        <CoverBlock />
        <div style={{ minWidth: 0, width: "100%" }}>
          <h1><Text w="55%" /></h1>
          <div className="people"><Text w={120} /></div>
          <div className="chips" style={{ marginTop: 12 }}>
            {range(3).map((i) => <Block key={i} className="chip" w={[64, 48, 56][i]} />)}
          </div>
          <div className="actions">
            {range(actions).map((i) => <Block key={i} className="btn lg" w={i ? 92 : 150} style={{ boxShadow: "none", border: 0 }} />)}
          </div>
          <div className="desc" style={{ marginTop: 16 }}>
            <Text w="96%" />
            <br />
            <Text w="88%" />
            <br />
            <Text w="60%" />
          </div>
        </div>
      </div>
    </Busy>
  );
}

/** A page header with a round avatar (person page). */
export function AvatarTitleSkeleton() {
  return (
    <h1>
      <Block w={48} h={48} r={24} style={{ flex: "none" }} />
      <Text w={140} />
    </h1>
  );
}

// ---------- cards ----------
/** Task / ingest cards (.card.task): status icon, title and one line, a small button on the right. */
export function TaskSkeleton({ n = 3, tall }: { n?: number; tall?: boolean }) {
  return (
    <Busy>
      {range(n).map((i) => (
        <div key={i} className="card task">
          <div className="top" style={tall ? { alignItems: "flex-start" } : undefined}>
            {tall ? <CoverBlock className="task-cover" /> : <Block className="task-ic" />}
            <div className="grow">
              <div className="title"><Text w={i % 2 ? "36%" : "48%"} /></div>
              <div className="msg"><Text w={i % 2 ? "22%" : "30%"} /></div>
              {tall ? <div className="msg"><Text w="40%" /></div> : null}
            </div>
            {tall ? null : <Block w={56} h={32} r={9} />}
          </div>
        </div>
      ))}
    </Busy>
  );
}

/** Source results (.sgrid of .card.sitem): cover, two lines, chips. */
export function SourceGridSkeleton({ n = 6 }: { n?: number }) {
  return (
    <Busy className="sgrid">
      {range(n).map((i) => (
        <div key={i} className="card sitem sk-card">
          <div className="sitem-cover"><CoverBlock /></div>
          <div className="grow">
            <div className="t"><Text w={i % 2 ? "58%" : "76%"} /></div>
            <div className="s"><Text w="40%" /></div>
            <div className="chips">
              <Block className="chip" w={44} />
              <Block className="chip" w={52} />
            </div>
          </div>
        </div>
      ))}
    </Busy>
  );
}

/** Chips in a row (source pickers, tabs). */
export function ChipsSkeleton({ n = 4, big }: { n?: number; big?: boolean }) {
  return (
    <Busy className="chips" style={{ marginBottom: 18, gap: 10 }}>
      {range(n).map((i) => <Block key={i} className="chip" w={[72, 60, 84, 66][i % 4]} h={big ? 34 : undefined} />)}
    </Busy>
  );
}

/** Underlined tabs (.tabs). */
export function TabsSkeleton({ n = 4 }: { n?: number }) {
  return (
    <Busy className="tabs">
      {range(n).map((i) => (
        <span key={i} className="tab-sk"><Text w={[48, 36, 56, 40][i % 4]} /></span>
      ))}
    </Busy>
  );
}

/** "Continue reading" / library cards on the home page (.cont). */
export function ContSkeleton({ n = 2, cover = true }: { n?: number; cover?: boolean }) {
  return (
    <Busy className="cont">
      {range(n).map((i) => (
        <div key={i} className="card cont-card">
          {cover ? <CoverBlock /> : <Block className="ibtn" r={11} />}
          <div className="info">
            <b><Text w="70%" /></b>
            <span><Text w="40%" /></span>
            {cover ? <div className="bar" /> : null}
          </div>
        </div>
      ))}
    </Busy>
  );
}

/** List tiles (.ctile). */
export function CollectionGridSkeleton({ n = 6 }: { n?: number }) {
  return (
    <Busy className="bgrid cgrid">
      {range(n).map((i) => (
        <div key={i} className="bcard sk-card">
          <div className="ctile sk" />
          <div className="t"><Text w="60%" /></div>
          <div className="a"><Text w="30%" /></div>
        </div>
      ))}
    </Busy>
  );
}
