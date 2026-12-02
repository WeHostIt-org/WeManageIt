// useVariables keeps a dashboard's variables while it is on view: their
// options load in dependency order, a change refreshes the variables that
// use it, query variables with "on time range change" reload when the
// range changes, and the values follow the link (var-<name>=…).
import { useCallback, useEffect, useRef, useState } from "react";
import { message } from "../../lib/api";
import type { AdHocFilter, Variable } from "./model";
import { hashParams, setHashParams } from "./model";
import {
  choose,
  dependents,
  fromURL,
  loadOptions,
  order,
  setValues,
  toURL,
} from "./variables";

type Ctx = {
  range: { from: number; to: number };
  rangeKey: string;
  dashboard: string;
  timezone?: string;
};

const needsLoad = (v: Variable, initial: boolean) =>
  v.type !== "adhoc" &&
  (v.type !== "query" || initial ? true : v.refresh === 2);

export function useVariables(
  defs: Variable[] | undefined,
  key: string,
  ctx: Ctx,
) {
  const [vars, setVars] = useState<Variable[]>(defs ?? []);
  const [loading, setLoading] = useState<Record<string, boolean>>({});
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [ready, setReady] = useState(!(defs ?? []).length);
  const [cycles, setCycles] = useState<string[]>([]);
  const ctxRef = useRef(ctx);
  ctxRef.current = ctx;
  const seq = useRef(0);

  const refresh = useCallback(
    async (
      names: string[],
      base: Variable[],
      mine: number,
    ): Promise<Variable[]> => {
      let cur = base;
      const sorted = order(cur);
      setCycles(sorted.cycles);
      for (const n of sorted.order) {
        if (!names.includes(n)) continue;
        const v = cur.find((x) => x.name === n);
        if (!v) continue;
        setLoading((l) => ({ ...l, [n]: true }));
        try {
          const c = ctxRef.current;
          const opts = await loadOptions(v, {
            range: c.range,
            vars: cur,
            dashboard: c.dashboard,
            timezone: c.timezone,
          });
          if (mine !== seq.current) return cur;
          cur = cur.map((x) => (x.name === n ? choose(x, opts) : x));
          setErrors((e) => {
            const next = { ...e };
            delete next[n];
            return next;
          });
        } catch (e) {
          setErrors((x) => ({ ...x, [n]: message(e) }));
          // Keep the saved choice so the panels still run.
          cur = cur.map((x) =>
            x.name === n
              ? choose(
                  x,
                  x.options?.length
                    ? x.options
                    : (Array.isArray(x.current?.value)
                        ? x.current!.value
                        : [x.current?.value ?? ""]
                      )
                        .filter(Boolean)
                        .map((s) => ({ text: String(s), value: String(s) })),
                )
              : x,
          );
        } finally {
          setLoading((l) => ({ ...l, [n]: false }));
        }
      }
      return cur;
    },
    [],
  );

  // A new dashboard (or a saved change): start from its variables and the
  // link's values.
  useEffect(() => {
    const init = fromURL(defs ?? [], hashParams());
    const mine = ++seq.current;
    setVars(init);
    if (!init.length) {
      setReady(true);
      return;
    }
    setReady(false);
    void refresh(
      init.filter((v) => needsLoad(v, true)).map((v) => v.name),
      init,
      mine,
    ).then((v) => {
      if (mine !== seq.current) return;
      setVars(v);
      setReady(true);
    });
    // key stands for the dashboard and its version.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  // A new time range reloads the variables that ask for it.
  const first = useRef(true);
  useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    const names = vars
      .filter((v) => v.type === "query" && v.refresh === 2)
      .map((v) => v.name);
    if (!names.length) return;
    const mine = ++seq.current;
    // This load supersedes a first load still running, so it ends the
    // wait for the variables too.
    void refresh(names, vars, mine).then((v) => {
      if (mine !== seq.current) return;
      setVars(v);
      setReady(true);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ctx.rangeKey]);

  // The link follows the values.
  useEffect(() => {
    if (!ready) return;
    const p = hashParams();
    toURL(vars, p);
    setHashParams(p);
  }, [vars, ready]);

  const varsRef = useRef(vars);
  varsRef.current = vars;
  const set = useCallback(
    (name: string, values: string[]) => {
      const next = varsRef.current.map((v) =>
        v.name === name ? setValues(v, values) : v,
      );
      varsRef.current = next;
      setVars(next);
      const deps = dependents(next, name);
      if (deps.length) {
        const mine = ++seq.current;
        void refresh(deps, next, mine).then(
          (v) => mine === seq.current && setVars(v),
        );
      }
    },
    [refresh],
  );

  const setFilters = useCallback((name: string, filters: AdHocFilter[]) => {
    setVars((cur) => cur.map((v) => (v.name === name ? { ...v, filters } : v)));
  }, []);

  return { vars, loading, errors, ready, cycles, set, setFilters };
}
