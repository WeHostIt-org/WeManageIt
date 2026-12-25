import { useEffect } from "react";
import { createPortal } from "react-dom";
import { formatDateTime } from "../../lib/datetime";
import { priorityLabels, type IssuePage } from "./model";

/** PrintIssues prints a list of issues as a plain table, then calls
 * onDone. The table shows on paper only. */
export function PrintIssues({
  title,
  page,
  onDone,
}: {
  title: string;
  page: IssuePage;
  onDone: () => void;
}) {
  useEffect(() => {
    // print() waits for the dialog in most browsers; afterprint covers the
    // ones where it returns at once.
    window.addEventListener("afterprint", onDone, { once: true });
    window.print();
    return () => window.removeEventListener("afterprint", onDone);
  }, []);
  return createPortal(
    <div className="work-print">
      <h1>{title}</h1>
      <p>
        {page.items.length} of {page.total} issues, printed{" "}
        {formatDateTime(new Date().toISOString())}.
      </p>
      <table>
        <thead>
          <tr>
            <th>Key</th>
            <th>Summary</th>
            <th>Type</th>
            <th>Status</th>
            <th>Priority</th>
            <th>Assignee</th>
            <th>Due</th>
          </tr>
        </thead>
        <tbody>
          {page.items.map((i) => (
            <tr key={i.id}>
              <td>{i.key}</td>
              <td>{i.summary}</td>
              <td>{i.typeName}</td>
              <td>{i.statusName}</td>
              <td>{priorityLabels[i.priority] ?? i.priority}</td>
              <td>{i.assigneeName || "Unassigned"}</td>
              <td>{i.dueDate ?? ""}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>,
    document.body,
  );
}
