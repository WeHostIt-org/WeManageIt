// PanelRow is what a row of a side panel shows, the same for what needs the
// person (header/needs.tsx) and for executions (jobs/RunningList.tsx): an
// icon column, a title, one quiet line and the time at the end. It goes in
// the row's own button or link, in a ul.need-list.
import type { ReactNode } from "react";
import { Ago } from "./workspace";
import "./header/needs.css";

export function PanelRow({
  icon,
  title,
  meta,
  at,
  children,
}: {
  icon: ReactNode;
  title: ReactNode;
  meta?: ReactNode;
  at?: string | null;
  // Under the line, such as a progress bar.
  children?: ReactNode;
}) {
  return (
    <>
      <span className="need-icon">{icon}</span>
      <span className="need-text">
        {title}
        {meta && <small>{meta}</small>}
        {children}
      </span>
      {at && <Ago at={at} short />}
    </>
  );
}
