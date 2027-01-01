// The lines of a contract or a quote as a table, with what they come to.
import { TableWrap } from "../../components/ui";
import { money } from "./model";
import {
  billedName,
  cash,
  cost,
  lineTotal,
  plain,
  type PaperLine,
  type SoldLine,
} from "./money";

export function SoldTable({
  label,
  lines,
  discount,
  sums,
  currency,
}: {
  label: string;
  lines: (SoldLine | PaperLine)[];
  discount: string;
  sums: { month: string; year: string; once: string };
  currency: string;
}) {
  const rows: [string, string][] = [
    ["Each Month, Before Tax", sums.month],
    ["Each Year, Before Tax", sums.year],
    ["Once, Before Tax", sums.once],
  ];
  return (
    <TableWrap label={label} className="bz-table bz-sold">
      <table>
        <thead>
          <tr>
            <th scope="col">Service</th>
            <th scope="col" className="num">
              Quantity
            </th>
            <th scope="col" className="num">
              Price
            </th>
            <th scope="col" className="num">
              Amount
            </th>
          </tr>
        </thead>
        <tbody>
          {lines.length === 0 && (
            <tr>
              <td colSpan={4} className="muted">
                No services yet
              </td>
            </tr>
          )}
          {lines.map((l, i) => (
            <tr key={i}>
              <th scope="row">
                {l.name || "Not named yet"}
                <small>{billedName(l.billed)}</small>
              </th>
              <td className="num">
                {l.billed === "hour" ? "As Used" : plain(l.quantity)}
              </td>
              <td className="num">{cost(l.price, currency)}</td>
              <td className="num">
                {l.billed === "hour" ? "—" : money(lineTotal(l), currency)}
              </td>
            </tr>
          ))}
        </tbody>
        <tfoot>
          {cash(discount) > 0n && (
            <tr>
              <th scope="row" colSpan={3}>
                Discount
              </th>
              <td className="num">{plain(discount)}%</td>
            </tr>
          )}
          {rows
            .filter(([, v]) => cash(v) > 0n)
            .map(([name, v]) => (
              <tr key={name}>
                <th scope="row" colSpan={3}>
                  {name}
                </th>
                <td className="num">{cost(v, currency)}</td>
              </tr>
            ))}
        </tfoot>
      </table>
    </TableWrap>
  );
}
